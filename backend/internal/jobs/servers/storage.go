package servers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
)

func init() {
	live.Register("ServerStorageCheckJob", checkStorage, live.Options{Tries: 1, Timeout: time.Minute})
}

func checkStorage(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	var args struct{ Percentage json.RawMessage }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if !env.Functional(server) {
		return nil
	}
	percentage, err := apiwrite.Decode(orNull(args.Percentage))
	if err != nil {
		return err
	}
	if percentage == nil {
		out, err := d.Remote.Run(ctx, server.Server, []string{"df / --output=pcent | tr -cd 0-9"}, remote.Opts{IgnoreErrors: true})
		if err != nil {
			return err
		}
		percentage = out.Text
	}
	usage := apiwrite.Float(percentage)
	if text := strings.TrimSpace(apiwrite.String(percentage)); text == "" || text == "0" {
		return nil
	}
	if usage > float64(server.DiskThreshold) {
		return env.Notify(ctx, server.TeamID, `Server\HighDiskUsage`, handoff.Args{
			"server": handoff.Model("Server", server.ID), "disk_usage": int64(usage), "server_disk_usage_notification_threshold": server.DiskThreshold,
		})
	}
	if diskRecovered(usage, server.DiskThreshold) {
		_, err = env.Unthrottle(ctx, server.ID, `Server\HighDiskUsage`)
	}
	return err
}

// diskRecovered is HighDiskUsage::hasRecovered().
func diskRecovered(usage float64, threshold int64) bool { return usage <= float64(threshold)-5 }

func orNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
