package misc

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/serverstate"
	"app/internal/stopping"
)

func init() {
	live.Register("PrepareImageScannerJob", prepareImageScannerJob, live.Options{
		Tries: 10, MaxExceptions: 1, Timeout: imagescan.PrepareTimeout, Unique: &live.Unique{ID: scanServerID, For: imagescan.PrepareTimeout},
		Failed: prepareImageScannerFailed,
	})
	live.Register("ScanHostPackagesJob", scanHostPackagesJob, live.Options{
		Tries: 6, MaxExceptions: 1, Timeout: imagescan.MaxLock, Unique: &live.Unique{ID: scanServerID, For: imagescan.MaxLock, UntilProcessing: true},
		Failed: func(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
			id, err := scanServerID(ctx, d, raw)
			if err != nil {
				return err
			}
			return environment(d).Cache.Forget(ctx, "server-host-scan-running:"+id)
		},
	})
}

func scanServerID(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct{ Server handoff.ModelRef }
	err := json.Unmarshal(raw, &args)
	return itoa(args.Server.ID), err
}

// scanServer also loads a server in the trash, as fresh() of a queued model does.
func scanServer(ctx context.Context, d *live.Deps, raw json.RawMessage) (*stopping.Server, *imagescan.Scanner, error) {
	var args struct{ Server handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, nil, err
	}
	server, err := stopping.LoadServer(ctx, d.DB, args.Server.ID, true)
	if err != nil {
		return nil, nil, err
	}
	if server == nil {
		return nil, nil, live.ErrMissingModel
	}
	scanner, err := imagescan.New(ctx, d.DB, server.Server, d.Instance.Root)
	if err != nil {
		return nil, nil, err
	}
	scanner.Run, scanner.Cache, scanner.Now = d.Remote, environment(d).Cache, d.Now
	return server, scanner, nil
}

func preparation(d *live.Deps, server *serverstate.Server, scanner *imagescan.Scanner) imagescan.Preparation {
	return imagescan.Preparation{
		Scanner: scanner,
		Enabled: func(ctx context.Context) (bool, error) { return imagescan.Enabled(ctx, d.DB, server.ID) },
		Changed: func(ctx context.Context) error {
			return d.Queue.Push(ctx, handoff.Job{Class: `App\Events\ImageScanUpdated`, Args: handoff.Args{"teamId": server.TeamID, "resourceUuid": server.UUID, "scanUuid": "prepare"}})
		},
	}
}

func prepareImageScannerJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	server, scanner, err := scanServer(ctx, d, raw)
	if err != nil || server.IsTransferredAway() {
		return err
	}
	if enabled, err := imagescan.Enabled(ctx, d.DB, server.ID); err != nil || !enabled {
		return err
	}
	p := preparation(d, server.Server, scanner)
	release, ok, err := scanner.Lock(ctx)
	if err == nil && !ok {
		attempt := live.Attempt(ctx)
		if attempt >= 10 {
			return p.SetState(ctx, "failed", "busy")
		}
		return live.Release([]time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}[min(max(attempt, 1), 3)-1])
	}
	if err == nil {
		defer release()
		err = p.Prepare(ctx)
	}
	if err != nil && ctx.Err() == nil {
		warn("cannot prepare the image scanner of server %d: %v", server.ID, err)
		return p.SetState(ctx, "failed", "connection")
	}
	return err
}

func prepareImageScannerFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	server, scanner, err := scanServer(ctx, d, raw)
	if err != nil {
		return err
	}
	return preparation(d, server.Server, scanner).SetState(ctx, "failed", "")
}

func scanHostPackagesJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	server, scanner, err := scanServer(ctx, d, raw)
	if err != nil {
		return err
	}
	env, marker := environment(d), "server-host-scan-running:"+itoa(server.ID)
	request, requested, err := env.Cache.Get(ctx, marker)
	if err != nil {
		return err
	}
	enabled, err := imagescan.Enabled(ctx, d.DB, server.ID)
	if err != nil {
		return err
	}
	if enabled && !server.IsTransferredAway() && env.Functional(server.Server) {
		release, ok, err := scanner.Lock(ctx)
		if err != nil {
			return err
		}
		if ok {
			err = scanner.ScanHost(ctx, d.DB)
			release()
		} else if live.Attempt(ctx) < 6 {
			return live.Release(5 * time.Minute)
		} else {
			err = scanner.RecordFailure(ctx, d.DB, "lock_busy", apiwrite.M())
		}
		if err != nil {
			return err
		}
	}
	// A request during this scan queued a new one, which removes its own marker.
	if now, found, err := env.Cache.Get(ctx, marker); err != nil {
		return err
	} else if found == requested && now == request {
		if err := env.Cache.Forget(ctx, marker); err != nil {
			return err
		}
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Events\ServerPatchCheckFinished`, Args: handoff.Args{"teamId": server.TeamID, "serverUuid": server.UUID}})
}
