package misc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

const (
	maxScanTries    = 10
	maxPulledTries  = 3 // Later runs wait for an image that is still being pulled.
	maxLatestImages = 5
	queuedScan      = "queued"
)

func init() {
	live.Register("ScanResourceImagesJob", scanResourceImagesJob, live.Options{
		Tries: maxScanTries, MaxExceptions: 1, Timeout: maxLatestImages * imagescan.MaxLock, DeleteWhenMissingModels: true, Limits: scanResourceLimits,
		Failed: func(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
			r, err := loadResourceScan(ctx, d, raw)
			if err != nil {
				return err
			}
			return r.clearMarks(ctx)
		},
	})
}

// scanRetryDelay is the wait after a busy lock.
func scanRetryDelay(ctx context.Context) error {
	return live.Release([]time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}[min(max(live.Attempt(ctx), 1), 3)-1])
}

// resourceScan is one ScanResourceImagesJob.
type resourceScan struct {
	Resource          handoff.ModelRef `json:"resource"`
	Deployment        *int64           `json:"deploymentQueueId"`
	Images            []string         `json:"imageRefs"`
	RetryMissingImage bool             `json:"retryWhenImageMissing"`
	BaseImage         string           `json:"baseImageRef"`
	Pull              bool             `json:"pullWhenMissing"`

	d           *live.Deps
	env         *serverstate.Env
	owners      []*apivulnerabilities.Owner // The parts of a service, else the resource itself.
	server      *stopping.Server
	pullRequest int64
}

func loadResourceScan(ctx context.Context, d *live.Deps, raw json.RawMessage) (*resourceScan, error) {
	r := &resourceScan{d: d, env: environment(d)}
	if err := json.Unmarshal(raw, r); err != nil {
		return nil, err
	}
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if r.Resource.Model == "Service" {
			r.owners, err = apivulnerabilities.LoadOwners(u, "Service", r.Resource.ID)
			return err
		}
		owner, err := apivulnerabilities.LoadOwner(u, r.Resource.Model, r.Resource.ID)
		if owner != nil {
			r.owners = append(r.owners, owner)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(r.owners) == 0 {
		return nil, live.ErrMissingModel
	}
	var server sql.NullInt64
	if r.Deployment != nil && r.isApplication() {
		err := d.DB.QueryRowContext(ctx, "SELECT server_id,COALESCE(pull_request_id,0) FROM application_deployment_queues WHERE id=$1 AND application_id=$2",
			*r.Deployment, itoa(r.Resource.ID)).Scan(&server, &r.pullRequest)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if err != nil {
			r.Deployment = nil
		}
	} else {
		r.Deployment = nil
	}
	for _, id := range []sql.NullInt64{server, r.owners[0].Server} {
		if r.server == nil && id.Valid {
			if r.server, err = stopping.LoadServer(ctx, d.DB, id.Int64, false); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

func (r *resourceScan) isApplication() bool { return r.Resource.Model == "Application" }

func scanResourceLimits(ctx context.Context, d *live.Deps, raw json.RawMessage) (timeout, lock time.Duration, err error) {
	r, err := loadResourceScan(ctx, d, raw)
	if err == live.ErrMissingModel {
		return time.Minute, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	images := len(r.Images)
	if images == 0 || r.isApplication() && r.Deployment == nil {
		images = max(images, maxLatestImages, len(r.owners))
	}
	if r.isApplication() && r.Deployment == nil {
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			count, err := apivulnerabilities.ComposeImageCount(u, r.Resource.ID)
			images = max(images, count)
			return err
		}); err != nil {
			return 0, 0, err
		}
	}
	each := time.Duration(imagescan.MaxLock)
	if r.server != nil {
		scanner, err := imagescan.New(ctx, d.DB, r.server.Server, d.Instance.Root)
		if err != nil {
			return 0, 0, err
		}
		each = scanner.LockTime()
	}
	return time.Duration(images) * each, 0, nil
}

func scanImages(ctx context.Context, d *live.Deps, server *serverstate.Server) (*imagescan.Images, error) {
	scanner, err := imagescan.New(ctx, d.DB, server, d.Instance.Root)
	if err != nil {
		return nil, err
	}
	cache := environment(d).Cache
	scanner.Run, scanner.Cache, scanner.Now = d.Remote, cache, d.Now
	return &imagescan.Images{Scanner: scanner, DB: d.DB, Write: d.Write, Values: cache, Queue: d.Queue, Report: func(err error) { warn("after the scan of an image on server %d: %v", server.ID, err) }}, nil
}

// markedOwners have a mark that shows a scan as queued.
func (r *resourceScan) markedOwners() []*apivulnerabilities.Owner {
	if r.isApplication() {
		if len(r.Images) == 0 {
			return nil
		}
		return r.owners
	}
	return slices.DeleteFunc(slices.Clone(r.owners), func(o *apivulnerabilities.Owner) bool { return !o.Target })
}

// clearMarks removes the marks that no scan replaced, for example of a scan that could not start.
func (r *resourceScan) clearMarks(ctx context.Context) error {
	cache := r.env.Cache
	for _, o := range r.markedOwners() {
		stage, err := imagescan.Progress(ctx, cache, o, "stage")
		if err != nil {
			return err
		}
		if stage != queuedScan {
			continue
		}
		if err := cmp.Or(imagescan.ForgetProgress(ctx, cache, o), r.d.Queue.Push(ctx, handoff.Job{Class: `App\Events\ImageScanUpdated`,
			Args: handoff.Args{"teamId": o.Team, "resourceUuid": o.UUID, "scanUuid": queuedScan, "final": true}})); err != nil {
			return err
		}
	}
	return nil
}

type imageTarget struct {
	imagescan.Target
	id string // The image that a container runs, or empty.
}

func (t imageTarget) key() string {
	key := t.Owner.Key() + ":" + t.Ref
	if t.id != "" {
		key += "@" + t.id
	}
	return key
}

func (r *resourceScan) targets(ctx context.Context) ([]imageTarget, error) {
	var targets []imageTarget
	add := func(o *apivulnerabilities.Owner, ref, id string) {
		t := imageTarget{imagescan.Target{Owner: o, Ref: ref}, id}
		if !slices.ContainsFunc(targets, func(known imageTarget) bool { return known.key() == t.key() }) {
			targets = append(targets, t)
		}
	}
	if !r.isApplication() {
		if len(r.Images) > 0 {
			for _, ref := range r.Images {
				add(r.owners[0], ref, "")
			}
			return targets, nil
		}
		for _, o := range r.owners {
			if o.Target {
				add(o, o.Image, "")
			}
		}
		return targets, nil
	}
	containers := r.containerImages(ctx)
	if r.Deployment == nil && len(containers) > 0 {
		for _, c := range containers {
			add(r.owners[0], c[1], c[0])
		}
		return targets, nil
	}
	refs := r.Images
	if len(refs) == 0 {
		rows, err := r.d.DB.QueryContext(ctx, `SELECT image_ref FROM image_scans WHERE resource_type=$1 AND resource_id=$2 AND status='completed' ORDER BY scanned_at DESC,id DESC`,
			r.owners[0].Morph(), r.owners[0].ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				return nil, err
			}
			if len(refs) < maxLatestImages && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for _, ref := range refs {
		id := ""
		if i := slices.IndexFunc(containers, func(c [2]string) bool { return c[1] == ref }); i >= 0 {
			id = containers[i][0]
		}
		add(r.owners[0], ref, id)
	}
	return targets, nil
}

var runningImageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// containerImages gives the ID and the reference of the images of the containers. A tag can point to another image than a container runs.
func (r *resourceScan) containerImages(ctx context.Context) (images [][2]string) {
	filters := []string{"label=coolify.pullRequestId=" + itoa(r.pullRequest)}
	script := "container_ids=$({ " + strings.Join(stopping.OwnerCommands("application", r.owners[0].UUID, filters, filters, "{{.ID}}"), "; ") + "; } | sort -u)" +
		`; [ -z "$container_ids" ] || docker container inspect --format ` + remote.Quote("{{.Image}} {{.Config.Image}}") + " $container_ids"
	out, err := r.d.Remote.Run(ctx, r.server.Server.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		warn("cannot list the containers of application %d: %v", r.Resource.ID, err)
		return nil
	}
	for line := range strings.SplitSeq(out.Text, "\n") {
		id, ref, _ := strings.Cut(strings.TrimSpace(line), " ")
		if !runningImageID.MatchString(id) || slices.ContainsFunc(images, func(known [2]string) bool { return known[0] == id }) {
			continue
		}
		images = append(images, [2]string{id, cmp.Or(strings.TrimSpace(ref), id)})
	}
	return images
}

// unlinkStoppedImages takes the images that no container runs out of the current results. They stay as history.
func (r *resourceScan) unlinkStoppedImages(ctx context.Context, targets []imageTarget) error {
	var running []string
	for _, t := range targets {
		if t.id != "" {
			running = append(running, t.id)
		}
	}
	if len(running) == 0 {
		return nil
	}
	latest, err := imagescan.LatestDeployment(ctx, r.d.DB, r.Resource.ID)
	if err != nil || !latest.Valid {
		return err
	}
	_, err = r.d.DB.ExecContext(ctx, `UPDATE image_scans SET deployment_queue_id=NULL,updated_at=$6 WHERE resource_type=$1 AND resource_id=$2 AND server_id=$3
 AND deployment_queue_id=$4 AND NOT image_id=ANY($5)`, r.owners[0].Morph(), r.Resource.ID, r.server.ID, latest.Int64, running, r.d.Now().UTC().Format(time.DateTime))
	return err
}

func scanResourceImagesJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	r, err := loadResourceScan(ctx, d, raw)
	if err != nil {
		return err
	}
	if r.server == nil {
		return r.clearMarks(ctx)
	}
	images, err := scanImages(ctx, d, r.server.Server)
	if err != nil {
		return err
	}
	// A released job starts again, so the images of its earlier runs are in the cache.
	doneKey := "image-scan:start-done:" + live.ID(ctx)
	stored, err := images.Values.GetValue(ctx, doneKey)
	if err != nil {
		return err
	}
	done := []string{}
	for _, item := range stored.Items() {
		if key, ok := item.Value.Str(); ok {
			done = append(done, key)
		}
	}
	targets, err := r.targets(ctx)
	if err != nil {
		return err
	}
	if r.Deployment == nil && r.isApplication() {
		if err := r.unlinkStoppedImages(ctx, targets); err != nil {
			return err
		}
	}
	missing := false
	for _, t := range targets {
		if slices.Contains(done, t.key()) {
			continue
		}
		request := imagescan.Request{Target: t.Target, Deployment: r.Deployment, ImageID: t.id, Pull: r.Pull, Retries: live.Attempt(ctx) < maxScanTries}
		if r.isApplication() {
			request.BaseImage = r.BaseImage
		}
		result, err := images.Scan(ctx, request)
		if err != nil {
			return err
		}
		if request.Retries && result.Scan == 0 && result.Code == "lock_busy" {
			return cmp.Or(images.Values.PutValue(ctx, doneKey, done, 2*time.Hour), scanRetryDelay(ctx))
		}
		if r.RetryMissingImage && live.Attempt(ctx) < maxPulledTries && result.Code == "image_missing" {
			missing = true
			// Only the last run shows the error.
			if err := images.Values.Forget(ctx, imagescan.ErrorKey(t.Owner)); err != nil {
				return err
			}
			continue
		}
		done = append(done, t.key())
	}
	if missing {
		return cmp.Or(images.Values.PutValue(ctx, doneKey, done, 2*time.Hour), live.Release(2*time.Minute))
	}
	return r.clearMarks(ctx)
}
