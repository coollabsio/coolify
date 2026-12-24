package misc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/phpserialize"
	"app/internal/stopping"
)

const (
	rescanTime = 10 * time.Hour
	day        = 24 * time.Hour
	keepRescan = (30 + 7) * day // The longest interval that a user can select, and a week.
)

func init() {
	live.Register("ImageRescanJob", imageRescanJob, live.Options{
		Tries: maxScanTries, MaxExceptions: 1, Timeout: rescanTime, Unique: &live.Unique{ID: scanServerID, For: rescanTime},
	})
}

// rescanProgress is what the earlier runs of a released job did.
type rescanProgress struct {
	database                   bool
	done                       []string
	scanned, completed, errors int64
}

type rescan struct {
	d       *live.Deps
	server  *stopping.Server
	images  *imagescan.Images
	prepare imagescan.Preparation
	last    bool // The last run goes on without the steps that find the scanner busy.
	due     bool
	rescanProgress
}

func (r *rescan) key(name string) string { return "image-rescan:" + name + ":" + itoa(r.server.ID) }

func (r *rescan) progressKey(ctx context.Context) string {
	return "image-rescan:progress:" + live.ID(ctx)
}

func (r *rescan) loadProgress(ctx context.Context) error {
	state, err := r.images.Values.GetValue(ctx, r.progressKey(ctx))
	if state == nil || err != nil {
		return err
	}
	r.database = state.Get("database").Truthy()
	for _, item := range state.Get("done").Items() {
		id, _ := item.Value.Str()
		r.done = append(r.done, id)
	}
	r.scanned, _ = state.Get("scanned").Integer()
	r.completed, _ = state.Get("completed").Integer()
	r.errors, _ = state.Get("errors").Integer()
	return nil
}

func (r *rescan) retryLater(ctx context.Context) error {
	state := phpserialize.List()
	state.Set("database", phpserialize.Boolean(r.database))
	state.Set("done", phpserialize.From(slices.Clip(append([]string{}, r.done...))))
	state.Set("scanned", phpserialize.Number(r.scanned))
	state.Set("completed", phpserialize.Number(r.completed))
	state.Set("errors", phpserialize.Number(r.errors))
	return cmp.Or(r.images.Values.PutValue(ctx, r.progressKey(ctx), state, 12*time.Hour), scanRetryDelay(ctx))
}

// isDue tells whether the interval of the server passed since the last rescan that worked. Days 0 turn it off.
func (r *rescan) isDue(ctx context.Context) (bool, error) {
	var days int
	if err := r.d.DB.QueryRowContext(ctx, "SELECT COALESCE(max(image_rescan_days),0) FROM server_settings WHERE server_id=$1", r.server.ID).Scan(&days); err != nil || days <= 0 {
		return false, err
	}
	last, _, err := r.images.Values.Get(ctx, r.key("last"))
	at, invalid := time.Parse(time.DateOnly, last)
	return invalid != nil || at.AddDate(0, 0, days).Format(time.DateOnly) <= r.d.Now().UTC().Format(time.DateOnly), err
}

func (r *rescan) scanHost(ctx context.Context) error {
	return r.d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ScanHostPackagesJob`, Args: handoff.Args{"server": handoff.Model("Server", r.server.ID)}})
}

func imageRescanJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	server, scanner, err := scanServer(ctx, d, raw)
	if err != nil {
		return err
	}
	if enabled, err := imagescan.Enabled(ctx, d.DB, server.ID); err != nil || !enabled || server.IsTransferredAway() || !environment(d).Functional(server.Server) {
		return err
	}
	images, err := scanImages(ctx, d, server.Server)
	if err != nil {
		return err
	}
	r := &rescan{d: d, server: server, images: images, prepare: preparation(d, server.Server, scanner), last: live.Attempt(ctx) >= maxScanTries}
	if err := r.loadProgress(ctx); err != nil {
		return err
	}
	if r.due, err = r.isDue(ctx); err != nil {
		return err
	}
	if !r.due {
		if err := r.prepare.KeepState(ctx); err != nil {
			return err
		}
	} else if !r.database {
		updated, err := r.prepare.UpdateDatabase(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			warn("cannot update the vulnerability database of server %d: %v", server.ID, err)
		} else if !updated && !r.last {
			return r.retryLater(ctx)
		}
		r.database = true
	}

	containers, cut, listed, err := scanner.Containers(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !listed {
		warn("cannot list the containers of server %d: %v", server.ID, err)
		if err := images.Values.Forget(ctx, r.progressKey(ctx)); err != nil || !r.due {
			return err
		}
		return cmp.Or(imagescan.RecordRescan(ctx, images.Values, server.ID, false, d.Now()), r.scanHost(ctx))
	}
	running, err := r.running(ctx, containers)
	if err != nil {
		return err
	}
	if r.due {
		if err := r.scan(ctx, running); err != nil {
			return err
		}
		succeeded := r.completed > 0 || r.scanned == 0 && r.errors == 0
		if err := imagescan.RecordRescan(ctx, images.Values, server.ID, succeeded, d.Now()); err != nil {
			return err
		}
		if succeeded {
			if err := images.Values.PutValue(ctx, r.key("last"), d.Now().UTC().Format(time.DateOnly), keepRescan); err != nil {
				return err
			}
		}
	}
	if err := images.Values.Forget(ctx, r.progressKey(ctx)); err != nil {
		return err
	}
	if err := r.countEndedIgnores(ctx); err != nil {
		warn("cannot count the ended ignores of team %d: %v", server.TeamID, err)
	}
	// A cut list would make running images look stopped.
	if !cut {
		if err := images.CleanUp(ctx, scanner, running); err != nil {
			warn("cannot delete the old image scans of server %d: %v", server.ID, err)
		}
	}
	if ctx.Err() != nil || !r.due {
		return ctx.Err()
	}
	return r.scanHost(ctx)
}

// running are the images with the resources that run them. Each resource is once in the list of an image.
func (r *rescan) running(ctx context.Context, containers []imagescan.Container) (running []imagescan.Running, err error) {
	owners, err := containerstatus.LoadOwners(ctx, r.d.DB, r.server.ID)
	if err != nil {
		return nil, err
	}
	return running, r.d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		running = nil
		for _, c := range containers {
			found, err := owners.Of(ctx, c.Labels)
			if err != nil {
				return err
			}
			if found == nil {
				continue
			}
			owner, err := apivulnerabilities.LoadOwner(u, found.Model, found.ID)
			if err != nil {
				return err
			}
			if owner != nil {
				running = append(running, imagescan.Running{Target: imagescan.Target{Owner: owner, Ref: c.Ref}, Image: c.Image})
			}
		}
		return nil
	})
}

func (r *rescan) scan(ctx context.Context, running []imagescan.Running) error {
	for _, one := range running {
		if slices.Contains(r.done, one.Image) {
			continue
		}
		var targets []imagescan.Target
		for _, other := range running {
			if other.Image == one.Image && !slices.ContainsFunc(targets, func(t imagescan.Target) bool { return t.Owner.Key() == other.Owner.Key() }) {
				targets = append(targets, other.Target)
			}
		}
		results, err := r.images.Rescan(ctx, one.Image, targets, !r.last)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			r.errors++
			warn("cannot scan an image on server %d again: %v", r.server.ID, err)
		} else if !r.last && len(results) > 0 && !slices.ContainsFunc(results, func(result imagescan.Result) bool { return result.Scan > 0 || result.Code != "lock_busy" }) {
			return r.retryLater(ctx)
		}
		r.scanned += int64(len(results))
		for _, result := range results {
			if result.Code == "" {
				r.completed++
			}
		}
		for _, result := range results {
			if result.Code != "" {
				continue
			}
			if err := r.checkVersions(ctx, result.Scan); ctx.Err() != nil {
				return ctx.Err()
			} else if err != nil {
				warn("cannot look for newer versions of an image on server %d: %v", r.server.ID, err)
			}
		}
		r.done = append(r.done, one.Image)
	}
	return nil
}

// checkVersions does the work of RefreshCandidatesJob under the lock of that job. A busy scanner leaves it to the job.
func (r *rescan) checkVersions(ctx context.Context, id int64) error {
	scan, err := loadVersionScan(ctx, r.d, id)
	if err != nil || scan == nil || scan.Fresh || !scan.Needed() {
		return err
	}
	release, ok, err := r.images.Values.Lock(ctx, `laravel_unique_job:App\Jobs\RefreshCandidatesJob:`+itoa(id), imagescan.VersionCheckTime)
	if err != nil || !ok {
		return err
	}
	err = r.images.Check(ctx, id, 0, true)
	release()
	if errors.Is(err, imagescan.ErrLockBusy) {
		return r.images.QueueCheck(ctx, id)
	}
	return err
}

// countEndedIgnores runs once a day for a team. The problems of an ignore that ended count again.
func (r *rescan) countEndedIgnores(ctx context.Context) error {
	var found bool
	var refresh func(*apiwrite.Unit) error
	err := r.d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		found, refresh, err = apivulnerabilities.EndedIgnores(u, r.server.TeamID)
		return err
	})
	if err != nil || !found {
		return err
	}
	first, err := r.images.Values.AddValue(ctx, "image-scan:ended-ignores:"+itoa(r.server.TeamID)+":"+r.d.Now().UTC().Format(time.DateOnly), true, day)
	if err != nil || !first {
		return err
	}
	if refresh == nil {
		return r.d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\RefreshImageScanSummariesJob`, Args: handoff.Args{"teamId": r.server.TeamID}})
	}
	return r.d.Write.InTx(ctx, refresh)
}
