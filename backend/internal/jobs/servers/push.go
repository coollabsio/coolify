package servers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/serverstate"
)

func init() {
	live.Register("PushServerUpdateJob", pushUpdate, live.Options{Tries: 1, Timeout: 30 * time.Second, Overlap: oneAtATime("push-server-update-", 30*time.Second)})
}

// pushUpdate handles the containers and the disk usage that Sentinel reported.
func pushUpdate(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	var args struct{ Data json.RawMessage }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	value, err := apiwrite.Decode(orNull(args.Data))
	if err != nil {
		return err
	}
	data, _ := value.(*apiwrite.Map)
	if data.Len() == 0 {
		return errors.New("No data provided")
	}
	report := containerstatus.NewReport(data)
	missing, err := report.ProxyMissing(ctx, env, server)
	if err != nil {
		return err
	}
	if missing && proxyMayStart(env, server) {
		return runInPHP(ctx, d, "PushServerUpdateJob", handoff.Args{"server": handoff.Model("Server", server.ID), "data": data})
	}
	usage, _ := data.Get("filesystem_usage_root").(*apiwrite.Map)
	if err := diskReported(ctx, env, server, usage.Get("used_percentage")); err != nil {
		return err
	}
	// A build server has no resources.
	if server.IsBuild() {
		return nil
	}
	return report.Apply(ctx, env, server)
}

// proxyMayStart has the checks of CheckProxy that need no command. The other checks, which look for used ports, and
// the start of the proxy run in PHP.
func proxyMayStart(env *serverstate.Env, server *serverstate.Server) bool {
	return env.Functional(server) && !server.IsBuild() && server.Proxy.Get("type") != nil && server.ProxyType() != "NONE" && !apiwrite.Bool(server.Proxy.Get("force_stop"))
}

// diskReported starts the storage check when the usage is high and changed. It lets the next high usage alert again
// when the usage is low.
func diskReported(ctx context.Context, env *serverstate.Env, server *serverstate.Server, percentage any) error {
	if percentage == nil {
		return nil
	}
	id := strconv.FormatInt(server.ID, 10)
	last, high := "storage-check:"+id, "storage-high:"+id
	usage := apiwrite.Float(percentage)
	if usage >= float64(server.DiskThreshold) {
		text := apiwrite.String(percentage)
		if stored, _, err := env.Cache.Get(ctx, last); err != nil || stored == text {
			return err
		}
		if err := env.Cache.Put(ctx, last, text, 10*time.Minute); err != nil {
			return err
		}
		if err := env.Cache.Put(ctx, high, "1", 0); err != nil {
			return err
		}
		return env.Push(ctx, `App\Jobs\ServerStorageCheckJob`, handoff.Args{"server": handoff.Model("Server", server.ID), "percentage": percentage})
	}
	if err := env.Cache.Forget(ctx, last); err != nil || !diskRecovered(usage, server.DiskThreshold) {
		return err
	}
	if _, wasHigh, err := env.Cache.Get(ctx, high); err != nil || !wasHigh {
		return err
	}
	if err := env.Cache.Forget(ctx, high); err != nil {
		return err
	}
	_, err := env.Unthrottle(ctx, server.ID, `Server\HighDiskUsage`)
	return err
}
