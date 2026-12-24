package misc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/stopping"
)

func init() {
	live.Register("RefreshCandidatesJob", refreshCandidatesJob, live.Options{
		Tries: maxScanTries, MaxExceptions: 1, Timeout: imagescan.VersionCheckTime, DeleteWhenMissingModels: true,
		Unique: &live.Unique{ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			return itoa(checkedScan(raw)), nil
		}, For: imagescan.VersionCheckTime},
		Failed: versionCheckFailed,
	})
}

func checkedScan(raw json.RawMessage) int64 {
	var args struct {
		Scan handoff.ModelRef `json:"scan"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return 0
	}
	return args.Scan.ID
}

func loadVersionScan(ctx context.Context, d *live.Deps, id int64) (scan *apivulnerabilities.VersionScan, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		scan, err = apivulnerabilities.LoadVersionScan(u, id)
		return err
	})
	return scan, err
}

func refreshCandidatesJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	id := checkedScan(raw)
	var exists bool
	if err := d.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM image_scans WHERE id=$1)", id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return live.ErrMissingModel
	}
	env := environment(d)
	scan, err := loadVersionScan(ctx, d, id)
	if err != nil {
		return err
	}
	// A deployment or the daily scan checked it meanwhile.
	if scan == nil || scan.Fresh {
		return imagescan.ForgetCheck(ctx, env.Cache, id)
	}
	server, err := stopping.LoadServer(ctx, d.DB, scan.Server, false)
	if err != nil {
		return err
	}
	if server == nil || !env.Functional(server.Server) {
		return cmp.Or(imagescan.GiveUpCheck(ctx, d.Write, id), imagescan.ForgetCheck(ctx, env.Cache, id))
	}
	images, err := scanImages(ctx, d, server.Server)
	if err != nil {
		return err
	}
	if err := images.Check(ctx, id, 0, live.Attempt(ctx) < maxScanTries); errors.Is(err, imagescan.ErrLockBusy) {
		return scanRetryDelay(ctx)
	} else if err != nil {
		return err
	}
	return imagescan.ForgetCheck(ctx, env.Cache, id)
}

// versionCheckFailed sends an alert that waits for this check.
func versionCheckFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	id := checkedScan(raw)
	scan, err := loadVersionScan(ctx, d, id)
	if err := cmp.Or(imagescan.ForgetCheck(ctx, environment(d).Cache, id), err); err != nil || scan == nil {
		return err
	}
	return cmp.Or(imagescan.GiveUpCheck(ctx, d.Write, id), d.Queue.Push(ctx, handoff.Job{Class: `App\Events\ImageScanUpdated`,
		Args: handoff.Args{"teamId": scan.Owner.Team, "resourceUuid": scan.Owner.UUID, "scanUuid": scan.UUID, "final": true}}))
}
