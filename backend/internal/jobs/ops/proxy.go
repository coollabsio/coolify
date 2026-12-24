package ops

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"

	"github.com/redis/go-redis/v9"
)

func init() {
	live.Register("RestartProxyJob", restartProxy, live.Options{Tries: 1, Timeout: 2 * time.Minute, Overlap: &live.Overlap{
		ExpireAfter: 2 * time.Minute,
		Key: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
			_, server, err := load(ctx, d, raw)
			if err != nil {
				return "", err
			}
			return "restart-proxy-" + server.UUID, nil
		},
	}})
	live.RegisterAction(`Proxy\StartProxy`, startProxy)
	live.Register("RefreshDefaultRedirectJob", refreshDefaultRedirect, live.Options{Tries: 1, Timeout: 2 * time.Minute})
}

func envOf(d *live.Deps) *serverstate.Env {
	locks, _ := d.Queue.Redis.(*redis.Client)
	return &serverstate.Env{
		DB: d.DB, Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix},
		Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Version: d.Instance.Version, Root: d.Instance.Root, Storage: remote.ConfigFromEnv().StorageDir,
	}
}

// load reads the server argument, also a deleted server, as Laravel does for a queued job.
func load(ctx context.Context, d *live.Deps, raw json.RawMessage) (*serverstate.Env, *serverstate.Server, error) {
	var args struct{ Server *handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, nil, err
	}
	if args.Server == nil {
		return nil, nil, errors.New("the job has no server")
	}
	server, err := serverstate.Load(ctx, d.DB, args.Server.ID)
	if errors.Is(err, remote.ErrServerNotFound) {
		err = live.ErrMissingModel
	}
	return envOf(d), server, err
}

func withProxy(ctx context.Context, d *live.Deps, raw json.RawMessage, run func(p *proxy.Proxy) error) error {
	_, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		records, err := u.ListTrashed("server", "id", "id=$1", server.ID)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return live.ErrMissingModel
		}
		p, err := proxy.Open(u, records[0])
		if err != nil {
			return err
		}
		return run(p)
	})
}

func restartProxy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	return withProxy(ctx, d, raw, (*proxy.Proxy).Restart)
}

func startProxy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct{ Async, Force, Restarting bool }{Async: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if !args.Async {
		return live.ErrRunInPHP
	}
	return withProxy(ctx, d, raw, func(p *proxy.Proxy) error { return p.Start(args.Force, args.Restarting) })
}

// refreshDefaultRedirect writes the current catch-all of a running proxy that has an outdated one.
func refreshDefaultRedirect(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ ClaimedHash *string }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	env, server, err := load(ctx, d, raw)
	if err != nil || server.IsTransferredAway() || !env.Functional(server) {
		return err
	}
	if running, err := proxy.Running(ctx, env, server); err != nil || !running {
		return err
	}
	if err := (proxy.Files{Env: env, Server: server}).SetupDefaultRedirect(ctx); err != nil || args.ClaimedHash == nil {
		return err
	}
	// Only after success: a kept claim is the backoff for a failed refresh.
	return proxy.ReleaseRefresh(ctx, env, server, *args.ClaimedHash)
}
