package servers

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/serverstate"
)

func init() {
	live.Register("ServerCheckJob", checkServer, live.Options{Tries: 1, Timeout: time.Minute, Overlap: oneAtATime("server-check-", time.Minute), Failed: countTimeout})
	live.RegisterAction(`Docker\GetContainersStatus`, checkContainers, live.Options{Timeout: 2 * time.Minute, Unique: &live.Unique{UntilProcessing: true, For: time.Minute, ID: serverUUID}})
}

func serverUUID(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	return oneAtATime("", 0).Key(ctx, d, raw)
}

// checkContainers reads the state of all containers of a server.
func checkContainers(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil || !env.Functional(server) {
		return err
	}
	return containerstatus.Update(ctx, env, server, nil)
}

// checkServer checks the containers, Sentinel, the log drain and the proxy of a server without Sentinel reports.
// ServerConnectionCheckJob decides whether the server is reachable.
func checkServer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	if !env.Functional(server) {
		if !server.Settings.Reachable {
			return containerstatus.MarkExited(ctx, env, server.ID)
		}
		return nil
	}
	if server.SwarmWorker || server.IsBuild() {
		return nil
	}
	containers, err := containerstatus.Inspect(ctx, env, server)
	if err != nil {
		return err
	}
	ref := handoff.Args{"server": handoff.Model("Server", server.ID)}
	checkProxy := env.ProxySet(server) && !apiwrite.Bool(server.Proxy.Get("force_stop"))
	if checkProxy {
		changing, err := env.ProxyTransition(ctx, server)
		if err != nil {
			return err
		}
		checkProxy = !changing
	}
	proxy := containers.Named("coolify-proxy", "coolify-proxy_traefik")
	if checkProxy && proxy == nil {
		return runInPHP(ctx, d, "ServerCheckJob", ref)
	}
	if err := containerstatus.Update(ctx, env, server, &containers); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		// The other checks continue when the status of a resource fails.
		log.Printf("cannot update the resources of server %d: %v", server.ID, err)
	}
	if server.SentinelEnabled() {
		if err := env.Push(ctx, `App\Jobs\CheckAndStartSentinelJob`, ref); err != nil {
			return err
		}
	}
	if server.FluentBitLogDrain() {
		drain := containers.Named("coolify-log-drain", "")
		start := drain == nil || drain.State() != "running"
		if !start {
			if start, err = containerstatus.ClaimLogDrainRefresh(ctx, env, server.UUID, drain.Labels()); err != nil {
				return err
			}
		}
		if start {
			if err := env.Push(ctx, `App\Actions\Server\StartLogDrain`, ref); err != nil {
				return err
			}
		}
	}
	if !checkProxy {
		return nil
	}
	return proxyChecked(ctx, env, server, proxy.State())
}

func proxyChecked(ctx context.Context, env *serverstate.Env, server *serverstate.Server, status any) error {
	if server.Proxy.Get("status") != status || server.Proxy.Get("redirect_enabled") == nil {
		if err := env.Save(ctx, env.DB, server, nil, apiwrite.M("status", status)); err != nil {
			return err
		}
	}
	if status != "running" {
		return nil
	}
	return containerstatus.RefreshDefaultRedirect(ctx, env, server)
}

// countTimeout is failed(). In PHP it also removes the job from the failed jobs.
func countTimeout(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	if !timedOut(cause) {
		return nil
	}
	id, err := serverID(raw)
	if err != nil {
		return err
	}
	_, err = envOf(d).CountUnreachable(ctx, id)
	return err
}
