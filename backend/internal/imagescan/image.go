package imagescan

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/phpserialize"
	"app/internal/remote"
)

const (
	iso8601      = "2006-01-02T15:04:05-07:00"
	maxPackages  = 10000
	maxLicenses  = 32
	dockerFailed = 125 // docker run did not start, for example without the file of a mount.
)

// Images scans images on a server and stores the results. PHP names it ScanImage.
type Images struct {
	*Scanner
	DB     *sql.DB
	Write  *apiwrite.Service
	Values remote.RedisCache
	Queue  *handoff.Queue
	Report func(error) // An error that does not stop the scan.

	started time.Time
}

// Target is a scan owner with the image reference that it runs.
type Target struct {
	Owner *apivulnerabilities.Owner
	Ref   string
}

// Request is one scan.
type Request struct {
	Target
	Deployment *int64
	ImageID    string // The image that a container runs. Its tag can point to another image by now.
	BaseImage  string
	Pull       bool          // Pull a missing image.
	Retries    bool          // The caller tries again when the lock is busy, so that is no error.
	NoVersions bool          // Do not look for newer versions.
	Wait       time.Duration // How long to wait for the lock.
}

// Result is a completed scan with its row, or an error code. Only the first failure of an image has a row.
type Result struct {
	Scan    int64
	Code    string
	Details *apiwrite.Map
}

type localImage struct {
	id, digest, platform string
	size                 int64
}

func (i localImage) hex() string { return strings.TrimPrefix(i.id, "sha256:") }

func progressKey(o *apivulnerabilities.Owner) string { return "image-scan:progress:" + o.Key() }

// ErrorKey is the cache key of the last error of an owner.
func ErrorKey(o *apivulnerabilities.Owner) string { return "image-scan:last-error:" + o.Key() }

func (i *Images) push(ctx context.Context, o *apivulnerabilities.Owner, scan string, final bool) error {
	return i.Queue.Push(ctx, handoff.Job{Class: `App\Events\ImageScanUpdated`, Args: handoff.Args{"teamId": o.Team, "resourceUuid": o.UUID, "scanUuid": scan, "final": final}})
}

// PutProgress stores the state that the pages show.
func PutProgress(ctx context.Context, values remote.RedisCache, o *apivulnerabilities.Owner, run, stage string, started time.Time, ttl time.Duration) error {
	state := phpserialize.List()
	state.Set("run_id", phpserialize.Text(run))
	state.Set("stage", phpserialize.Text(stage))
	state.Set("started_at", phpserialize.Text(started.UTC().Format(iso8601)))
	return values.PutValue(ctx, progressKey(o), state, ttl)
}

func (i *Images) progress(ctx context.Context, targets []Target, stage string) error {
	for _, t := range targets {
		if err := PutProgress(ctx, i.Values, t.Owner, i.id, stage, i.started, i.LockTime()); err != nil {
			return err
		}
		if err := i.push(ctx, t.Owner, i.id, false); err != nil {
			return err
		}
	}
	return nil
}

// Progress reads a field of the progress of an owner.
func Progress(ctx context.Context, values remote.RedisCache, o *apivulnerabilities.Owner, field string) (string, error) {
	state, err := values.GetValue(ctx, progressKey(o))
	if state == nil || err != nil {
		return "", err
	}
	text, _ := state.Get(field).Str()
	return text, nil
}

func ForgetProgress(ctx context.Context, values remote.RedisCache, o *apivulnerabilities.Owner) error {
	return values.Forget(ctx, progressKey(o))
}

// forgetProgress keeps the progress of another run.
func (i *Images) forgetProgress(ctx context.Context, o *apivulnerabilities.Owner) error {
	run, err := Progress(ctx, i.Values, o, "run_id")
	if err != nil || run != i.id {
		return err
	}
	return ForgetProgress(ctx, i.Values, o)
}

func (i *Images) rememberError(ctx context.Context, o *apivulnerabilities.Owner, code string, details *apiwrite.Map) error {
	stored := phpserialize.List()
	for _, key := range details.Keys() {
		stored.Set(key, phpserialize.From(details.Get(key)))
	}
	entry := phpserialize.List()
	entry.Set("code", phpserialize.Text(code))
	entry.Set("context", stored)
	entry.Set("at", phpserialize.Text(i.Now().UTC().Format(iso8601)))
	return i.Values.PutValue(ctx, ErrorKey(o), entry, week)
}

// Scan scans one image for its owner. A problem of the scan is a result with a code, not an error.
func (i *Images) Scan(ctx context.Context, r Request) (Result, error) {
	i.id, i.started = runID(), i.Now()
	if r.Owner.Off || i.Server.IsTransferredAway() {
		return i.unsaved("scanning_off", nil), nil
	}
	enabled, err := Enabled(ctx, i.DB, i.Server.ID)
	if err != nil {
		return Result{}, err
	}
	if !enabled {
		return i.unsaved("scanning_off", nil), nil
	}
	if _, err := apivulnerabilities.ParseImage(r.Ref); err != nil {
		return i.failBeforeRow(ctx, r.Owner, &failure{code: "unknown", detail: "invalid image reference '" + r.Ref + "' of " + r.Owner.Name + ": " + err.Error()})
	}
	if r.ImageID != "" && !validImageID.MatchString(r.ImageID) {
		return i.failBeforeRow(ctx, r.Owner, &failure{code: "unknown", detail: "invalid image ID"})
	}
	if _, err := apivulnerabilities.ParseImage(r.BaseImage); err != nil || len([]rune(r.BaseImage)) > 512 {
		r.BaseImage = ""
	}
	results, err := i.locked(ctx, []Target{r.Target}, r)
	if err != nil {
		return Result{}, err
	}
	if !r.NoVersions && results[0].Scan > 0 {
		if err := i.CheckVersions(ctx, results[0].Scan); err != nil {
			i.Report(err)
		}
	}
	return results[0], nil
}

// Rescan scans one local image for every owner that runs it. An image without a change is only marked as checked.
func (i *Images) Rescan(ctx context.Context, image string, targets []Target, retries bool) ([]Result, error) {
	i.id, i.started = runID(), i.Now()
	enabled, err := Enabled(ctx, i.DB, i.Server.ID)
	if err != nil || !enabled || i.Server.IsTransferredAway() {
		return nil, err
	}
	targets = slices.DeleteFunc(slices.Clone(targets), func(t Target) bool { return t.Owner.Off })
	if len(targets) == 0 {
		return nil, nil
	}
	if !validImageID.MatchString(image) {
		return i.failAll(ctx, targets, nil, nil, &failure{code: "unknown", detail: "invalid image ID"})
	}
	return i.locked(ctx, targets, Request{ImageID: image, Retries: retries})
}

func (i *Images) locked(ctx context.Context, targets []Target, r Request) ([]Result, error) {
	release, ok, err := i.Acquire(ctx, r.Wait)
	if err != nil {
		return nil, err
	}
	busy := &failure{code: "lock_busy"}
	if !ok && r.Retries {
		return slices.Repeat([]Result{i.unsaved(busy.code, nil)}, len(targets)), nil
	} else if !ok {
		return i.failAll(ctx, targets, nil, nil, busy)
	}
	results, err := i.Locked(ctx, targets, r)
	release()
	if err != nil {
		return nil, err
	}
	for _, result := range results {
		if result.Code != "" {
			continue
		}
		if err := i.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			return apivulnerabilities.AfterScan(u, result.Scan, apivulnerabilities.ScanEvent{Deployment: r.Deployment})
		}); err != nil {
			i.Report(err)
		}
	}
	return results, nil
}

// Locked scans under the lock that the caller holds. r holds what the targets share.
func (i *Images) Locked(ctx context.Context, targets []Target, r Request) ([]Result, error) {
	first := make([]bool, len(targets))
	for n, t := range targets {
		if err := i.DB.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM image_scans WHERE resource_type=$1 AND resource_id=$2 AND status='completed')",
			t.Owner.Morph(), t.Owner.ID).Scan(&first[n]); err != nil {
			return nil, err
		}
	}
	var image *localImage
	results, err := i.scan(ctx, targets, r, first, &image)
	if err != nil && ctx.Err() == nil {
		failed, expected := failureOf(err)
		if expected {
			results, err = i.failAll(ctx, targets, image, r.Deployment, failed)
		} else {
			for _, t := range targets {
				err = cmp.Or(i.rememberError(ctx, t.Owner, failed.code, failed.details("server", i.Server.Name)), err)
			}
		}
	}
	// The container of a stopped worker must not stay on the server.
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), shortStep)
	defer cancel()
	for _, t := range targets {
		err = cmp.Or(err, i.forgetProgress(last, t.Owner))
	}
	_, cleanupErr := i.execute(last, i.cleanup(), shortStep)
	return results, cmp.Or(ctx.Err(), err, cleanupErr)
}

func (i *Images) scan(ctx context.Context, targets []Target, r Request, first []bool, image **localImage) ([]Result, error) {
	if err := i.progress(ctx, targets, "database"); err != nil {
		return nil, err
	}
	built, err := i.databaseBuiltAt(ctx)
	if err != nil {
		return nil, err
	}
	if err := i.progress(ctx, targets, "inspect"); err != nil {
		return nil, err
	}
	ref := cmp.Or(r.ImageID, targets[0].Ref)
	found, err := i.inspect(ctx, ref)
	if r.Pull && r.ImageID == "" {
		found, err = i.pullMissing(ctx, targets[0], found, err)
	}
	if err != nil {
		return nil, err
	}
	if r.ImageID != "" && found.id != r.ImageID {
		return nil, &failure{code: "image_missing"}
	}
	*image = found
	if r.Owner == nil {
		if results, err := i.unchanged(ctx, targets, found.id, built); results != nil || err != nil {
			return results, err
		}
	}
	if err := i.progress(ctx, targets, "sbom"); err != nil {
		return nil, err
	}
	sbom, grype, err := i.report(ctx, targets, *found)
	if err != nil {
		return nil, err
	}
	text, cut := grype.lines("grype")
	report := parseReport(text, maxParsedFindings)
	report.Truncated = report.Truncated || cut
	slices.SortStableFunc(report.Findings, func(a, b Finding) int { return cmp.Compare(b.risk(), a.risk()) })
	results := make([]Result, len(targets))
	for n, t := range targets {
		if results[n].Scan, err = i.complete(ctx, t, r, *found, sbom, report, built, first[n]); err != nil {
			return nil, err
		}
	}
	return results, nil
}

var (
	validImageID   = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	localPlatform  = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+$`)
	localImageSize = regexp.MustCompile(`^[0-9]{1,18}$`)
)

func (s *Scanner) inspectImage(image apivulnerabilities.ImageRef) []string {
	ref := remote.Quote(image.String())
	return []string{
		s.removeContainer(), step("inspect", "docker image inspect --format '{{.Id}}' "+ref+" >/dev/null 2>&1"), "echo " + payloadStart,
		"docker image inspect --format " + remote.Quote("{{.Id}}|{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}|{{.Os}}/{{.Architecture}}|{{.Size}}") + " " + ref + " 2>/dev/null || true",
	}
}

func (s *Scanner) pull(image apivulnerabilities.ImageRef) []string {
	return []string{s.removeContainer(), step("pull", dockerconf.DockerConfigPrefix(s.Server.Server)+"timeout -k 10 600 docker pull "+remote.Quote(image.String())+" >/dev/null 2>&1")}
}

func (s *Scanner) inspect(ctx context.Context, ref string) (*localImage, error) {
	image, err := apivulnerabilities.ParseImage(ref)
	if err != nil {
		return nil, err
	}
	r, err := s.step(ctx, s.inspectImage(image), "inspect", shortStep)
	if err != nil {
		return nil, err
	}
	if !r.succeeded("inspect") {
		return nil, fail("image_missing", fmt.Sprintf("step inspect exited with code %d", r.code("inspect")))
	}
	parts := strings.Split(strings.Trim(r.payload, " \t\n\r\x00\v"), "|")
	if len(parts) != 4 || !validImageID.MatchString(parts[0]) || !localPlatform.MatchString(parts[2]) || !localImageSize.MatchString(parts[3]) {
		return nil, fail("unknown", "unexpected docker image inspect output: "+tail(r.payload))
	}
	found := &localImage{id: parts[0], platform: parts[2]}
	found.size, _ = strconv.ParseInt(parts[3], 10, 64)
	if at := strings.LastIndexByte(parts[1], '@'); at >= 0 && apivulnerabilities.ValidDigest(parts[1][at+1:]) {
		found.digest = parts[1][at+1:]
	}
	return found, nil
}

// pullMissing never pulls an image that the team builds.
func (i *Images) pullMissing(ctx context.Context, t Target, found *localImage, err error) (*localImage, error) {
	if failed, ok := err.(*failure); !ok || failed.code != "image_missing" {
		return found, err
	}
	var builds bool
	if err := i.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		builds, err = apivulnerabilities.BuildsImage(u, t.Owner, t.Ref)
		return err
	}); err != nil {
		return nil, err
	}
	if builds {
		return nil, err
	}
	if err := i.progress(ctx, []Target{t}, "pull"); err != nil {
		return nil, err
	}
	image, err := apivulnerabilities.ParseImage(t.Ref)
	if err != nil {
		return nil, err
	}
	r, err := i.step(ctx, i.pull(image), "pull", pullStep)
	if err != nil {
		return nil, err
	}
	if code := r.code("pull"); code != 0 {
		reason := "pull_failed"
		if stopped(code) {
			reason = "timeout"
		}
		return nil, fail(reason, fmt.Sprintf("step pull exited with code %d", code))
	}
	if err := i.progress(ctx, []Target{t}, "inspect"); err != nil {
		return nil, err
	}
	return i.inspect(ctx, t.Ref)
}

// report reuses the SBOM of the image on this server. It makes a new one when its file is gone.
func (i *Images) report(ctx context.Context, targets []Target, image localImage) (sbom int64, grype result, err error) {
	if sbom, err = i.findSBOM(ctx, image.id); err != nil {
		return 0, grype, err
	}
	match := func() error {
		if err := i.progress(ctx, targets, "vulnerabilities"); err != nil {
			return err
		}
		commands, err := i.grypeSBOM(image.hex())
		if err == nil {
			grype, err = i.step(ctx, commands, "grype", i.grypeStep())
		}
		return err
	}
	if sbom > 0 {
		if err := match(); err != nil {
			return 0, grype, err
		}
		if grype.code("grype") != dockerFailed {
			if err := grype.check("grype"); err != nil {
				return 0, grype, err
			}
			return sbom, grype, i.useSBOM(ctx, sbom)
		}
		if err := i.progress(ctx, targets, "sbom"); err != nil {
			return 0, grype, err
		}
	}
	if sbom, err = i.createSBOM(ctx, image, sbom); err != nil {
		return 0, grype, err
	}
	if err := match(); err != nil {
		return 0, grype, err
	}
	return sbom, grype, grype.check("grype")
}

// useSBOM keeps the SBOM of a running image.
func (i *Images) useSBOM(ctx context.Context, sbom int64) error {
	_, err := i.DB.ExecContext(ctx, "UPDATE image_sboms SET last_used_at=$2 WHERE id=$1", sbom, i.Now().UTC().Format(time.DateTime))
	return err
}

func (s *Scanner) sbomFromLocal(image localImage) []string {
	tmp := s.partialSBOM(image.hex())
	return slices.Concat(
		[]string{s.removeContainer(), s.removeWork()}, sbomDirectory(),
		[]string{
			"rm -f " + tmp + " || true", "mkdir -p -m 0700 " + remote.Quote(s.work("/in")) + " " + remote.Quote(s.work("/scratch")),
			step("save", "timeout -k 10 "+strconv.Itoa(max(600, s.syft))+" docker save -o "+remote.Quote(s.work("/in/image.tar"))+" "+remote.Quote(image.id)+" >/dev/null 2>&1"),
		},
		s.ownWork(nil), []string{s.writeSBOM(image.hex(), container{
			mounts: []string{"type=bind,src=" + s.work("/in") + ",dst=/in,readonly"}, args: []string{"scan", "docker-archive:/in/image.tar", "-o", "syft-json", "-q"},
		})}, s.finish("rm -f "+tmp+" || true"),
	)
}

// parsePackages is SyftPackageParser::parse().
func parsePackages(text string) (packages []any, truncated bool) {
	packages = []any{}
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.Trim(line, " \t\n\r\x00\v"); line == "" {
			continue
		}
		value, err := apiwrite.Decode([]byte(line))
		row, ok := value.(*apiwrite.Map)
		if err != nil || !ok {
			continue
		}
		id, name := field(row, "id", 64), field(row, "name", 214)
		if id == "" || name == "" {
			continue
		}
		if len(packages) == maxPackages {
			return packages, true
		}
		licenses := []any{}
		names, _ := row.Get("licenses").([]any)
		for _, value := range names {
			if license := scalar(value, 128); license != "" && len(licenses) < maxLicenses {
				licenses = append(licenses, license)
			}
		}
		packages = append(packages, apiwrite.M("id", id, "name", name, "version", field(row, "version", 128), "type", field(row, "type", 32),
			"licenses", licenses, "purl", field(row, "purl", 512), "layerId", field(row, "layer", 80)))
	}
	return packages, false
}

func (i *Images) createSBOM(ctx context.Context, image localImage, existing int64) (int64, error) {
	if err := i.checkDiskSpace(ctx, image.size); err != nil {
		return 0, err
	}
	r, err := i.step(ctx, i.sbomFromLocal(image), "save", i.sbomStep())
	if err != nil {
		return 0, err
	}
	if err := cmp.Or(r.check("save"), r.check("sbom")); err != nil {
		return 0, err
	}
	commands, err := i.packages(image.hex())
	if err != nil {
		return 0, err
	}
	if r, err = i.step(ctx, commands, "packages", packagesStep); err != nil {
		return 0, err
	}
	if err := r.check("packages"); err != nil {
		return 0, err
	}
	return i.saveSBOM(ctx, existing, image.id, image.platform, r)
}

func (i *Images) saveSBOM(ctx context.Context, existing int64, image, platform string, output result) (id int64, err error) {
	text, cut := output.lines("packages")
	packages, truncated := parsePackages(text)
	encoded, err := apiwrite.Encode(packages)
	if err != nil {
		return 0, err
	}
	now := i.Now().UTC().Format(time.DateTime)
	if existing > 0 {
		err = i.DB.QueryRowContext(ctx, "UPDATE image_sboms SET platform=$2,packages=$3,packages_truncated=$4,last_used_at=$5 WHERE id=$1 RETURNING id",
			existing, platform, string(encoded), truncated || cut, now).Scan(&id)
	} else {
		err = i.DB.QueryRowContext(ctx, `INSERT INTO image_sboms(server_id,image_id,platform,packages,packages_truncated,last_used_at) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`,
			i.Server.ID, image, platform, string(encoded), truncated || cut, now).Scan(&id)
	}
	return id, err
}

func (i *Images) findSBOM(ctx context.Context, image string) (id int64, err error) {
	err = i.DB.QueryRowContext(ctx, "SELECT COALESCE(max(id),0) FROM image_sboms WHERE server_id=$1 AND image_id=$2", i.Server.ID, image).Scan(&id)
	return id, err
}

// inTxTwice tries again when another run adds the same row.
func (i *Images) inTxTwice(ctx context.Context, fn func(u *apiwrite.Unit) error) error {
	err := i.Write.InTx(ctx, fn)
	if apiwrite.IsUniqueViolation(err) {
		err = i.Write.InTx(ctx, fn)
	}
	return err
}

const ownScan = "resource_type=$1 AND resource_id=$2 AND image_id=$3"

func fill(rec *apiwrite.Record, pairs ...any) error { return rec.Fill(apiwrite.M(pairs...)) }

func shortRef(ref string) string {
	runes := []rune(ref)
	return string(runes[:min(len(runes), 512)])
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (i *Images) complete(ctx context.Context, t Target, r Request, image localImage, sbom int64, report Report, built time.Time, first bool) (id int64, err error) {
	findings := make([]any, len(report.Findings))
	for n, f := range report.Findings {
		findings[n] = f.stored()
	}
	var eol any
	if report.EOL != nil {
		eol = report.EOL
	}
	var uuid string
	err = i.inTxTwice(ctx, func(u *apiwrite.Unit) error {
		builds, err := apivulnerabilities.BuildsImage(u, t.Owner, t.Ref)
		if err != nil {
			return err
		}
		rec, err := u.Load("image_scan", ownScan, t.Owner.Morph(), t.Owner.ID, image.id)
		if err != nil {
			return err
		}
		link, err := deploymentLink(u, t.Owner, rec, r.Deployment)
		if err != nil {
			return err
		}
		if rec == nil {
			rec = u.New("image_scan")
			if err := fill(rec, "resource_type", t.Owner.Morph(), "resource_id", t.Owner.ID, "image_id", image.id); err != nil {
				return err
			}
		}
		if link != nil {
			if err := rec.Set("deployment_queue_id", *link); err != nil {
				return err
			}
		}
		if r.BaseImage != "" {
			if err := rec.Set("base_image_ref", r.BaseImage); err != nil {
				return err
			}
		}
		if err := fill(rec, "server_id", i.Server.ID, "image_sbom_id", sbom, "repo_digest", nullable(image.digest), "image_ref", shortRef(t.Ref),
			"status", "completed", "error_code", nil, "error_context", nil, "summary", apiwrite.M("ignored", int64(0), "eol_distro", eol, "truncated", report.Truncated),
			"findings", findings, "builds_image", builds, "is_baseline", first, "grype_db_built_at", built.Format(time.DateTime),
			"scanned_at", i.Now().UTC().Format(time.DateTime)); err != nil {
			return err
		}
		if err := u.Save(rec); err != nil {
			return err
		}
		id, uuid = rec.ID(), rec.UUID()
		return apivulnerabilities.StoreStatus(u, id, true)
	})
	if err != nil {
		return 0, err
	}
	return id, i.finished(ctx, t.Owner, uuid)
}

func (i *Images) finished(ctx context.Context, o *apivulnerabilities.Owner, scan string) error {
	return cmp.Or(i.Values.Forget(ctx, ErrorKey(o)), i.forgetProgress(ctx, o), i.push(ctx, o, scan, true))
}

// deploymentLink is the deployment that a scan row joins, which decides the current scans of an application. A scan without
// a deployment joins the latest finished one. A preview never takes over the row of the application.
func deploymentLink(u *apiwrite.Unit, o *apivulnerabilities.Owner, rec *apiwrite.Record, deployment *int64) (*int64, error) {
	var linked sql.NullInt64
	isPreview := func(id int64) (preview bool, err error) {
		err = u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE(bool_or(pull_request_id<>0),false) FROM application_deployment_queues WHERE id=$1", id).Scan(&preview)
		return preview, err
	}
	linkedToPreview := false
	if rec != nil && rec.Get("deployment_queue_id") != nil {
		linked = sql.NullInt64{Int64: apiwrite.Int(rec.Get("deployment_queue_id")), Valid: true}
		var err error
		if linkedToPreview, err = isPreview(linked.Int64); err != nil {
			return nil, err
		}
	}
	if deployment != nil {
		if preview, err := isPreview(*deployment); err != nil || preview && rec != nil && !linkedToPreview {
			return nil, err
		}
		return deployment, nil
	}
	if o.Model != "Application" || linkedToPreview {
		return nil, nil
	}
	latest, err := LatestDeployment(u.Ctx, u.Tx, o.ID)
	if err != nil || !latest.Valid || linked.Valid && linked.Int64 >= latest.Int64 {
		return nil, err
	}
	return &latest.Int64, nil
}

// LatestDeployment is the latest finished deployment of an application, without previews.
func LatestDeployment(ctx context.Context, db remote.Querier, application int64) (latest sql.NullInt64, err error) {
	err = db.QueryRowContext(ctx, "SELECT max(id) FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id=0 AND status='finished'",
		strconv.FormatInt(application, 10)).Scan(&latest)
	return latest, err
}

// unchanged marks the scans as checked when Grype would give the same result: each owner has a scan with this SBOM and this
// database. It is nil when one of them needs a scan.
func (i *Images) unchanged(ctx context.Context, targets []Target, image string, built time.Time) (results []Result, err error) {
	uuids := make([]string, len(targets))
	err = i.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var sbom int64
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE(max(id),0) FROM image_sboms WHERE server_id=$1 AND image_id=$2", i.Server.ID, image).Scan(&sbom); err != nil || sbom == 0 {
			return err
		}
		scans := make([]*apiwrite.Record, len(targets))
		for n, t := range targets {
			rec, err := u.Load("image_scan", ownScan, t.Owner.Morph(), t.Owner.ID, image)
			if err != nil || rec == nil || rec.Text("status") != "completed" || rec.Get("server_id") != i.Server.ID || rec.Get("image_sbom_id") != sbom ||
				apiwrite.String(rec.Raw("grype_db_built_at")) != built.UTC().Format(time.DateTime) {
				return err
			}
			scans[n] = rec
		}
		now := i.Now().UTC().Format(time.DateTime)
		if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE image_sboms SET last_used_at=$2 WHERE id=$1", sbom, now); err != nil {
			return err
		}
		for n, rec := range scans {
			link, err := deploymentLink(u, targets[n].Owner, rec, nil)
			if err != nil {
				return err
			}
			if link != nil {
				if err := rec.Set("deployment_queue_id", *link); err != nil {
					return err
				}
			}
			if err := fill(rec, "image_ref", shortRef(targets[n].Ref), "is_baseline", false, "scanned_at", now); err != nil {
				return err
			}
			if err := u.Save(rec); err != nil {
				return err
			}
			if err := apivulnerabilities.StoreStatus(u, rec.ID(), false); err != nil {
				return err
			}
			results, uuids[n] = append(results, Result{Scan: rec.ID()}), rec.UUID()
		}
		return nil
	})
	for n := range results {
		err = cmp.Or(err, i.finished(ctx, targets[n].Owner, uuids[n]))
	}
	return results, err
}

func (i *Images) unsaved(code string, f *failure) Result {
	if f == nil {
		f = &failure{code: code}
	}
	return Result{Code: f.code, Details: f.details("server", i.Server.Name)}
}

func (i *Images) failAll(ctx context.Context, targets []Target, image *localImage, deployment *int64, f *failure) ([]Result, error) {
	results := make([]Result, len(targets))
	for n, t := range targets {
		var err error
		if results[n], err = i.failOne(ctx, t, image, deployment, f); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// failOne saves a failure only for an inspected image without a scan. An existing one keeps its results.
func (i *Images) failOne(ctx context.Context, t Target, image *localImage, deployment *int64, f *failure) (Result, error) {
	if image == nil {
		return i.failBeforeRow(ctx, t.Owner, f)
	}
	details := f.details("server", i.Server.Name)
	var uuid string
	result := Result{Code: f.code, Details: details}
	err := i.inTxTwice(ctx, func(u *apiwrite.Unit) error {
		uuid = ""
		rec, err := u.Load("image_scan", ownScan, t.Owner.Morph(), t.Owner.ID, image.id)
		if err != nil || rec != nil {
			return err
		}
		builds, err := apivulnerabilities.BuildsImage(u, t.Owner, t.Ref)
		if err != nil {
			return err
		}
		var link any
		if deployment != nil {
			link = *deployment
		}
		if rec, err = u.Create("image_scan", apiwrite.M("resource_type", t.Owner.Morph(), "resource_id", t.Owner.ID, "image_id", image.id, "server_id", i.Server.ID,
			"repo_digest", nullable(image.digest), "image_ref", shortRef(t.Ref), "deployment_queue_id", link, "status", "failed", "error_code", f.code,
			"error_context", details, "builds_image", builds)); err != nil {
			return err
		}
		uuid, result.Scan = rec.UUID(), rec.ID()
		return nil
	})
	if err != nil {
		return result, err
	}
	if uuid == "" {
		return i.failBeforeRow(ctx, t.Owner, f)
	}
	return result, cmp.Or(i.rememberError(ctx, t.Owner, f.code, details), i.forgetProgress(ctx, t.Owner), i.push(ctx, t.Owner, uuid, true))
}

func (i *Images) failBeforeRow(ctx context.Context, o *apivulnerabilities.Owner, f *failure) (Result, error) {
	result := i.unsaved("", f)
	other, err := Progress(ctx, i.Values, o, "run_id")
	if err != nil {
		return result, err
	}
	// A busy lock is no error of an owner that another run scans.
	if f.code != "lock_busy" || other == "" || other == i.id {
		if err := i.rememberError(ctx, o, f.code, result.Details); err != nil {
			return result, err
		}
	}
	return result, cmp.Or(i.forgetProgress(ctx, o), i.push(ctx, o, i.id, true))
}

// VersionCheckTime is the longest check: three scans and the calls to the registry.
const VersionCheckTime = 3*(3660+360+2*3660)*time.Second + 1800*time.Second

// CheckVersions queues RefreshCandidatesJob when a newer version can fix a problem of the scan.
func (i *Images) CheckVersions(ctx context.Context, scan int64) error {
	v, err := i.versions(ctx, scan)
	if err != nil || v == nil || v.Fresh || !v.Needed() {
		return err
	}
	return i.QueueCheck(ctx, scan)
}

func (i *Images) versions(ctx context.Context, scan int64) (v *apivulnerabilities.VersionScan, err error) {
	err = i.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		v, err = apivulnerabilities.LoadVersionScan(u, scan)
		return err
	})
	return v, err
}

func queuedCheckKey(scan int64) string {
	return "image-scan:version-check-queued:" + strconv.FormatInt(scan, 10)
}

// QueueCheck queues RefreshCandidatesJob.
func (i *Images) QueueCheck(ctx context.Context, scan int64) error {
	if err := i.Values.PutValue(ctx, queuedCheckKey(scan), true, VersionCheckTime); err != nil {
		return err
	}
	return i.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\RefreshCandidatesJob`, Args: handoff.Args{"scan": handoff.Model("ImageScan", scan)}})
}
