package ops

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/sentinelreport"
	"app/internal/serverstate"
	"app/models"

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
	live.RegisterAction(`Proxy\StopProxy`, stopProxy)
	live.RegisterEvent("ProxyStatusChanged", proxyChanged)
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
		model, err := models.Find[models.Server](models.WithTrashed(u.Ctx), server.ID)
		if err != nil {
			return err
		}
		if model == nil {
			return live.ErrMissingModel
		}
		p, err := proxy.Open(u, model)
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
	return withProxy(ctx, d, raw, func(p *proxy.Proxy) error {
		if !args.Async {
			return p.StartNow(args.Force, args.Restarting)
		}
		return p.Start(args.Force, args.Restarting)
	})
}

func stopProxy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		ForceStop, Restarting bool
		Timeout               int
	}{ForceStop: true, Timeout: 30}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return withProxy(ctx, d, raw, func(p *proxy.Proxy) error { return p.Stop(args.ForceStop, args.Timeout, args.Restarting) })
}

// proxyChanged is the listener of ProxyStatusChanged. It ignores data without a server and its team.
func proxyChanged(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Data struct {
			ServerID int64  `json:"server_id"`
			TeamID   *int64 `json:"team_id"`
		}
	}
	if json.Unmarshal(raw, &args) != nil || args.Data.TeamID == nil {
		return nil
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.First[models.Server](u.Ctx, "", "id=$1 AND team_id=$2", args.Data.ServerID, *args.Data.TeamID)
		if err != nil || server == nil {
			return err
		}
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		env := envOf(d)
		return p.Changed(ctx, proxy.Files{Env: env, Server: p.State}, func() error {
			versions, err := sentinelreport.TraefikVersions(ctx, env)
			if err != nil {
				return err
			}
			if versions.Len() == 0 {
				log.Printf("the Traefik versions are not available for the proxy of server %d", p.State.ID)
				p.Announce()
				return nil
			}
			// The job tells the browsers when it has the version.
			u.Dispatch(handoff.Job{Class: `App\Jobs\CheckTraefikVersionForServerJob`, Args: handoff.Args{"server": handoff.Model("Server", p.State.ID), "traefikVersions": versions}})
			return nil
		})
	})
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
