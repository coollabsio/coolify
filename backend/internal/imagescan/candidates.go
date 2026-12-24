package imagescan

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/remote"
)

const (
	maxTagScans     = 2 // Scans of other tags in one check. A newer build of the same tag comes on top.
	dailyScans      = 20
	majorReserve    = 5 // The scan of a major version only informs, so it leaves these scans for the others.
	registrySeconds = 30
	registryStep    = 90 * time.Second
)

// ErrLockBusy tells the caller of a version check to try again.
var ErrLockBusy = errors.New("another scan runs on the server")

var candidatePlatform = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+(/[a-z0-9]+)?$`)

// versionCheck looks for versions of an image, or of its base image, that fix problems. A problem of the registry or of a
// scan becomes the status of the check. PHP names it RefreshCandidates.
type versionCheck struct {
	*Images
	scan    *apivulnerabilities.VersionScan
	wait    time.Duration
	retries bool

	registryState
}

type registryState struct {
	image            apivulnerabilities.ImageRef
	login            *Login
	loginRead        bool
	needsLogin       bool
	anonymous        bool // A call without a login worked, so a later failure is no missing login.
	tagsCut          bool
	problem          string // The first problem.
	currentImageSize *int64
}

// checked is the result of a check.
type checked struct {
	status, problem string
	tagsCut         bool
	entries         []any
	origin          *apivulnerabilities.Origin // Only of a base image, as digest.
	digest          string
}

func (c checked) fields(at string, before ...any) *apiwrite.Map {
	entries := c.entries
	if entries == nil {
		entries = []any{}
	}
	m := apiwrite.M(before...)
	m.Set("status", c.status)
	m.Set("checked_at", at)
	m.Set("error", nullable(c.problem))
	m.Set("tags_truncated", c.tagsCut)
	if m.Has("image") {
		count, list := c.origin.Fields()
		m.Set("attributable", count)
		m.Set("attributable_ids", list)
		m.Set("current_digest", nullable(c.digest))
	}
	m.Set("entries", entries)
	return m
}

func (s *registryState) note(problem string) { s.problem = cmp.Or(s.problem, problem) }

// ForgetCheck tells the pages that no check is queued or runs.
func ForgetCheck(ctx context.Context, values remote.RedisCache, scan int64) error {
	return values.Forget(ctx, queuedCheckKey(scan))
}

// GiveUpCheck sends an alert that waits for a check that does not come.
func GiveUpCheck(ctx context.Context, write *apiwrite.Service, scan int64) error {
	return write.InTx(ctx, func(u *apiwrite.Unit) error {
		return apivulnerabilities.AfterScan(u, scan, apivulnerabilities.ScanEvent{CandidateCheck: true, GaveUp: true})
	})
}

// Check looks for newer versions of a scanned image and stores the result. With retries it returns ErrLockBusy instead of
// storing that the lock is busy.
func (i *Images) Check(ctx context.Context, scan int64, wait time.Duration, retries bool) error {
	v, err := i.versions(ctx, scan)
	if err != nil || v == nil {
		return err
	}
	if !v.Needed() {
		return i.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			return apivulnerabilities.AfterScan(u, scan, apivulnerabilities.ScanEvent{CandidateCheck: true})
		})
	}
	enabled, err := Enabled(ctx, i.DB, i.Server.ID)
	if err != nil {
		return err
	}
	if !enabled || v.Owner.Off || i.Server.IsTransferredAway() {
		return GiveUpCheck(ctx, i.Write, scan)
	}
	i.id = runID()
	c := &versionCheck{Images: i, scan: v, wait: wait, retries: retries && wait <= 0}
	image, base := checked{status: "skipped"}, (*checked)(nil)
	if v.Image {
		image, err = c.guarded(ctx, c.checkImage)
	}
	if v.Base && err == nil {
		var result checked
		result, err = c.guarded(ctx, c.checkBase)
		base = &result
	}
	if err != nil {
		return err
	}
	return c.store(ctx, image, base)
}

func (c *versionCheck) guarded(ctx context.Context, check func(context.Context) (checked, error)) (checked, error) {
	c.registryState = registryState{}
	result, err := check(ctx)
	if errors.Is(err, ErrLockBusy) || ctx.Err() != nil {
		return result, cmp.Or(ctx.Err(), err)
	}
	if err != nil {
		c.Report(err)
		result = checked{status: "failed", problem: "unknown"}
	}
	result.tagsCut = c.tagsCut
	return result, nil
}

func (c *versionCheck) store(ctx context.Context, image checked, base *checked) error {
	at := c.Now().UTC().Format(iso8601)
	fields := image.fields(at)
	if base != nil {
		fields.Set("base", base.fields(at, "image", c.scan.BaseRef))
	}
	gone := false
	err := c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rec, err := u.Load("image_scan", "id=$1", c.scan.ID)
		if gone = rec == nil; gone || err != nil {
			return err
		}
		if err := rec.Set("candidates", fields); err != nil {
			return err
		}
		return cmp.Or(u.Save(rec), apivulnerabilities.StoreStatus(u, c.scan.ID, true))
	})
	if gone || err != nil {
		return err
	}
	if err := c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return apivulnerabilities.AfterScan(u, c.scan.ID, apivulnerabilities.ScanEvent{CandidateCheck: true})
	}); err != nil {
		c.Report(err)
	}
	return cmp.Or(ForgetCheck(ctx, c.Values, c.scan.ID), c.push(ctx, c.scan.Owner, c.scan.UUID, true))
}

func (c *versionCheck) failed() checked {
	if c.needsLogin {
		return checked{status: "auth_required", problem: "registry_auth"}
	}
	return checked{status: "failed", problem: cmp.Or(c.problem, "registry")}
}

func isBetter(entry any) bool {
	fields, _ := entry.(*apiwrite.Map)
	return fields != nil && fields.Get("better") == true
}

// checkImage tries the smallest change first: a newer build of the same tag, the newest patch, then the newest tag of the major version.
func (c *versionCheck) checkImage(ctx context.Context) (checked, error) {
	var err error
	c.image, err = apivulnerabilities.ParseImage(c.scan.Ref)
	if err != nil || c.image.Digest != "" {
		return checked{status: "cannot_compare"}, nil
	}
	if c.scan.Platform == "" {
		return checked{status: "failed", problem: "unknown"}, nil
	}
	tag := cmp.Or(c.image.Tag, "latest")
	current := parseVersion(tag)
	var newer newerTags
	if current != nil {
		tags, ok, err := c.tags(ctx)
		if err != nil || !ok {
			return c.failed(), err
		}
		newer = selectTags(current, tags)
	}

	var entries []any
	var scanned []string
	if c.scan.Digest != "" {
		digest, err := c.digest(ctx, tag)
		if err != nil {
			return checked{}, err
		}
		if digest == "" && (c.needsLogin || current == nil) {
			return c.failed(), nil
		}
		if digest != "" && digest != c.scan.Digest {
			scanned = append(scanned, digest)
			entry, err := c.evaluate(ctx, "same_tag", tag, digest)
			if err != nil {
				return checked{}, err
			}
			if entry != nil {
				entries = append(entries, entry)
			}
		}
	}
	tagScans := 0
	for _, other := range []string{newer.patch, newer.line} {
		if other == "" {
			continue
		}
		digest, err := c.digest(ctx, other)
		if err != nil {
			return checked{}, err
		}
		if digest == "" {
			c.note("registry")
			continue
		}
		if digest == c.scan.Digest || slices.Contains(scanned, digest) {
			continue
		}
		scanned = append(scanned, digest)
		tagScans++
		entry, err := c.evaluate(ctx, "line", other, digest)
		if err != nil {
			return checked{}, err
		}
		if entry != nil {
			entries = append(entries, entry)
			if isBetter(entry) {
				break
			}
		}
	}
	better, compared := slices.ContainsFunc(entries, isBetter), len(entries) > 0
	if newer.major != "" {
		entry, err := c.majorEntry(ctx, newer.major, !better && tagScans < maxTagScans)
		if err != nil {
			return checked{}, err
		}
		entries = append(entries, entry)
	}
	result := checked{status: "no_better", problem: c.problem, entries: entries}
	switch {
	case better:
		result.status = "ok"
	case c.needsLogin:
		result.status = "auth_required"
	case c.problem != "":
		result.status = "failed"
	case current == nil && !compared:
		result.status = "cannot_compare"
	}
	return result, nil
}

// majorEntry is never an update, because a major version can need a migration. A scan only tells if it would fix the
// problems, so its own problems do not change the status of the check.
func (c *versionCheck) majorEntry(ctx context.Context, tag string, withScan bool) (*apiwrite.Map, error) {
	entry := apiwrite.M("ref", c.image.WithTag(tag).String(), "digest", nil, "kind", "major", "better", false, "fixed_ids", []any{},
		"fixes", nil, "added", nil, "left", nil, "eol", nil, "scanned_at", nil)
	if !withScan {
		return entry, nil
	}
	if left, err := c.dailyScansLeft(ctx); err != nil || left < majorReserve {
		return entry, err
	}
	problem, needsLogin := c.problem, c.needsLogin
	digest, err := c.digest(ctx, tag)
	var scanned *apiwrite.Map
	if err == nil && digest != "" {
		if scanned, err = c.evaluate(ctx, "major", tag, digest); errors.Is(err, ErrLockBusy) {
			err = nil
		}
	}
	c.problem, c.needsLogin = problem, needsLogin
	if err != nil || scanned == nil {
		return entry, err
	}
	fixes := scanned.Get("better")
	scanned.Set("better", false)
	scanned.Set("fixes_problems", fixes)
	return scanned, nil
}

// checkBase also scans the current base image when no newer one can be chosen, so that the actions know which findings come from it.
func (c *versionCheck) checkBase(ctx context.Context) (checked, error) {
	var err error
	if c.image, err = apivulnerabilities.ParseImage(c.scan.BaseRef); err != nil {
		return checked{status: "cannot_compare"}, nil
	}
	if c.scan.Platform == "" {
		return checked{status: "failed", problem: "unknown"}, nil
	}
	tag := cmp.Or(c.image.Tag, "latest")
	current := parseVersion(tag)
	if c.image.Digest != "" {
		current = nil
	}
	line := ""
	if current != nil {
		tags, ok, err := c.tags(ctx)
		if err != nil || !ok {
			return c.failed(), err
		}
		line = selectTags(current, tags).line
	}
	digest, lineDigest := c.image.Digest, ""
	if digest == "" {
		if digest, err = c.digest(ctx, tag); err != nil {
			return checked{}, err
		}
	}
	if digest != "" && line != "" {
		if lineDigest, err = c.digest(ctx, line); err != nil {
			return checked{}, err
		}
	}
	failed := func(origin *apivulnerabilities.Origin) checked {
		result := c.failed()
		result.origin, result.digest = origin, digest
		return result
	}
	if digest == "" || line != "" && lineDigest == "" {
		return failed(nil), nil
	}
	base, err := c.scanDigest(ctx, digest)
	if err != nil {
		return checked{}, err
	}
	if base == nil {
		return failed(nil), nil
	}
	result := checked{status: "no_better", problem: c.problem, origin: c.scan.FromBase(base), digest: digest}
	if current == nil {
		result.status, result.problem = "cannot_compare", ""
	}
	if line == "" || lineDigest == digest {
		return result, nil
	}
	candidate, err := c.scanDigest(ctx, lineDigest)
	if err != nil {
		return checked{}, err
	}
	if candidate == nil {
		return failed(result.origin), nil
	}
	entry := c.scan.CompareBase(c.image.WithTag(line).String(), lineDigest, base, candidate, result.origin, c.Now())
	result.entries = []any{entry}
	if isBetter(entry) {
		result.status = "ok"
	}
	return result, nil
}

func (c *versionCheck) evaluate(ctx context.Context, kind, tag, digest string) (*apiwrite.Map, error) {
	candidate, err := c.scanDigest(ctx, digest)
	if candidate == nil || err != nil {
		return nil, err
	}
	return c.scan.Compare(c.image.WithTag(tag).String(), digest, kind, candidate, c.Now()), nil
}

// try runs a step. It is not ok without an exit code.
func (c *versionCheck) try(ctx context.Context, commands []string, name string, timeout time.Duration) (r result, ok bool, err error) {
	output, err := c.execute(ctx, commands, timeout)
	r = parse(output)
	return r, err == nil && r.codes.Has(name), err
}

func (c *versionCheck) tryGrype(ctx context.Context, name string) (*apivulnerabilities.Candidate, int64, error) {
	commands, err := c.grypeSBOM(name)
	if err != nil {
		return nil, 0, err
	}
	r, ok, err := c.try(ctx, commands, "grype", c.grypeStep())
	if err != nil || !ok || r.code("grype") != 0 {
		return nil, r.code("grype"), err
	}
	text, cut := r.lines("grype")
	report := parseReport(text, maxParsedFindings)
	stored := make([]*apiwrite.Map, len(report.Findings))
	for n, f := range report.Findings {
		stored[n] = f.stored()
	}
	return apivulnerabilities.NewCandidate(stored, report.EOL, report.Truncated || cut), 0, nil
}

// scanDigest matches an image of the registry against the database. The package list of a digest stays on the server for
// the next check. It is nil after a problem.
func (c *versionCheck) scanDigest(ctx context.Context, digest string) (*apivulnerabilities.Candidate, error) {
	release, ok, err := c.Acquire(ctx, c.wait)
	if err != nil {
		return nil, err
	}
	if !ok && c.retries {
		return nil, ErrLockBusy
	}
	if !ok {
		c.note("lock_busy")
		return nil, nil
	}
	defer release()
	name := localImage{id: digest}.hex()
	existing, err := c.findSBOM(ctx, digest)
	if err != nil {
		return nil, err
	}
	if existing > 0 {
		candidate, code, err := c.tryGrype(ctx, name)
		if err != nil {
			return nil, err
		}
		if candidate != nil {
			return candidate, c.useSBOM(ctx, existing)
		}
		if code != dockerFailed {
			c.note("scan")
			return nil, nil
		}
	}
	if enough, err := c.hasDiskSpace(ctx); err != nil || !enough {
		c.note("disk")
		return nil, err
	}
	if reserved, err := c.reserveDailyScan(ctx); err != nil || !reserved {
		c.note("daily_limit")
		return nil, err
	}
	if !candidatePlatform.MatchString(c.scan.Platform) {
		return nil, errors.New("invalid platform of an image")
	}
	r, ok, err := c.try(ctx, c.sbomFromRegistry(c.image.Name+"@"+digest, name), "sbom", time.Duration(c.syft)*time.Second+stepMargin)
	if err == nil && ok && r.succeeded("sbom") {
		var commands []string
		if commands, err = c.packages(name); err == nil {
			r, ok, err = c.try(ctx, commands, "packages", packagesStep)
		}
	}
	if err != nil {
		return nil, err
	}
	if !ok || !r.succeeded("packages") {
		c.note("scan")
		return nil, nil
	}
	if _, err := c.saveSBOM(ctx, existing, digest, c.scan.Platform, r); err != nil {
		return nil, err
	}
	candidate, _, err := c.tryGrype(ctx, name)
	if candidate == nil {
		c.note("scan")
	}
	return candidate, err
}

func (c *versionCheck) sbomFromRegistry(ref, name string) []string {
	image, _ := apivulnerabilities.ParseImage(ref)
	tmp := c.partialSBOM(name)
	return slices.Concat(
		[]string{c.removeContainer(), c.removeWork()}, sbomDirectory(),
		[]string{"rm -f " + tmp + " || true", "mkdir -p -m 0700 " + remote.Quote(c.work("/scratch"))}, c.writeLogin(c.login), c.ownWork(c.login),
		[]string{c.writeSBOM(name, container{network: true, login: c.login, args: []string{"scan", "--platform", c.scan.Platform, "registry:" + image.String(), "-o", "syft-json", "-q"}})},
		c.finish("rm -f "+tmp+" || true"),
	)
}

// hasDiskSpace uses the size of the current image, or 0 when it is gone.
func (c *versionCheck) hasDiskSpace(ctx context.Context) (bool, error) {
	if c.currentImageSize == nil {
		c.currentImageSize = new(int64)
		if validImageID.MatchString(c.scan.ImageID) {
			image, err := apivulnerabilities.ParseImage(c.scan.ImageID)
			if err != nil {
				return false, err
			}
			r, ok, err := c.try(ctx, c.inspectImage(image), "inspect", shortStep)
			if err != nil {
				return false, err
			}
			parts := strings.Split(strings.Trim(r.payload, " \t\n\r\x00\v"), "|")
			if ok && r.succeeded("inspect") && len(parts) == 4 && localImageSize.MatchString(parts[3]) {
				*c.currentImageSize, _ = strconv.ParseInt(parts[3], 10, 64)
			}
		}
	}
	err := c.checkDiskSpace(ctx, *c.currentImageSize)
	if known := (*failure)(nil); errors.As(err, &known) {
		return false, nil
	}
	return err == nil, err
}

func (c *versionCheck) dailyScansLeft(ctx context.Context) (left int, err error) {
	err = c.DB.QueryRowContext(ctx, `SELECT CASE WHEN image_candidate_scans_date=$2::date THEN greatest(0, $3 - coalesce(image_candidate_scans_today, 0)) ELSE $3 END
 FROM server_settings WHERE server_id=$1`, c.Server.ID, c.Now().UTC().Format(time.DateOnly), dailyScans).Scan(&left)
	return left, err
}

func (c *versionCheck) reserveDailyScan(ctx context.Context) (bool, error) {
	now := c.Now().UTC()
	if _, err := c.DB.ExecContext(ctx, `UPDATE server_settings SET image_candidate_scans_today=0,image_candidate_scans_date=$2,updated_at=$3
 WHERE server_id=$1 AND (image_candidate_scans_date IS NULL OR image_candidate_scans_date<$2::date)`, c.Server.ID, now.Format(time.DateOnly), now.Format(time.DateTime)); err != nil {
		return false, err
	}
	done, err := c.DB.ExecContext(ctx, `UPDATE server_settings SET image_candidate_scans_today=image_candidate_scans_today+1,updated_at=$2
 WHERE server_id=$1 AND image_candidate_scans_today<$3`, c.Server.ID, now.Format(time.DateTime), dailyScans)
	if err != nil {
		return false, err
	}
	changed, err := done.RowsAffected()
	return changed > 0, err
}

func (c *versionCheck) regctl(name string, login *Login, args ...string) ([]string, error) {
	return c.capture(name, container{tool: "regctl", timeout: registrySeconds, network: true, login: login, args: args}, "", false)
}

// tags lists the tags of the image. The dependency proxy of GitLab has no list, so that one comes from Docker Hub without a login.
func (c *versionCheck) tags(ctx context.Context) (tags []string, ok bool, err error) {
	var text string
	if upstream, found := c.image.DockerHubUpstream(); found {
		commands, err := c.regctl("tags", nil, "tag", "ls", upstream.Name)
		if err != nil {
			return nil, false, err
		}
		r, ran, err := c.try(ctx, commands, "tags", registryStep)
		if err != nil {
			return nil, false, err
		}
		if !ran || !r.succeeded("tags") {
			c.note("registry")
			return nil, false, nil
		}
		text, _ = r.lines("tags")
	} else if text, ok, err = c.registry(ctx, "tags", "tag", "ls", c.image.Name); err != nil || !ok {
		return nil, false, err
	}
	tags = tagLines(text)
	c.tagsCut = len(tags) > maxTags
	return tags, true, nil
}

// digest is empty after a problem.
func (c *versionCheck) digest(ctx context.Context, tag string) (string, error) {
	text, ok, err := c.registry(ctx, "digest", "image", "digest", c.image.WithTag(tag).String())
	digest := strings.Trim(text, " \t\n\r\x00\v")
	if err != nil || !ok || !apivulnerabilities.ValidDigest(digest) {
		return "", err
	}
	return digest, nil
}

// registry asks without a login first. After a failure it reads the login of the registry of the image, once.
func (c *versionCheck) registry(ctx context.Context, name string, args ...string) (text string, ok bool, err error) {
	ask := func() (r result, ran bool, err error) {
		commands, err := c.regctl(name, c.login, args...)
		if err != nil {
			return r, false, err
		}
		return c.try(ctx, commands, name, registryStep)
	}
	r, ran, err := ask()
	if err != nil {
		return "", false, err
	}
	tls := slices.Contains(r.tls, name)
	switch {
	case ran && r.succeeded(name):
		c.anonymous = c.anonymous || c.login == nil
		text, _ = r.lines(name)
		return text, true, nil
	case ran && !stopped(r.code(name)) && tls:
		c.note("registry_tls")
		return "", false, nil
	case !ran || stopped(r.code(name)) || c.loginRead || c.anonymous:
		c.note("registry")
		return "", false, nil
	}

	c.loginRead = true
	config, err := c.execute(ctx, []string{readConfig}, 0)
	if err != nil {
		return "", false, err
	}
	registry := c.image.Registry()
	login, helper := findLogin(config, registryHost(registry))
	if login == nil {
		c.needsLogin = helper || !c.image.IsOfficial()
		c.note("registry")
		return "", false, nil
	}
	if registry != registryHost(registry) {
		return "", false, errors.New("the login is not for the registry of the image")
	}
	c.login = login
	if r, ran, err = ask(); err != nil {
		return "", false, err
	}
	if ran && r.succeeded(name) {
		text, _ = r.lines(name)
		return text, true, nil
	}
	if ran && slices.Contains(r.tls, name) {
		c.note("registry_tls")
		return "", false, nil
	}
	c.needsLogin = true
	c.note("registry")
	return "", false, nil
}
