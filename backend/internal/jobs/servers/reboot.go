package servers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"app/internal/connectioncheck"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/remote"
)

func init() {
	live.Register("CheckServerAfterRebootJob", checkReboot, live.Options{Tries: 1, Timeout: 12 * time.Minute})
}

// A stale delivery must never finish a later reboot.
func checkReboot(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		BootID   string
		Deadline int64
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	env, s, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	key := "server-rebooting:" + s.UUID
	boot, ok, err := env.Cache.Get(ctx, key)
	if err != nil || !ok || boot != args.BootID {
		return err
	}
	retry := false
	defer func() {
		if !retry {
			_ = env.Cache.ForgetOwned(ctx, key, boot)
		}
	}()
	if s.IsTransferredAway() {
		return nil
	}
	out, err := env.Remote.Run(ctx, s.Server, []string{"cat /proc/sys/kernel/random/boot_id"}, remote.Opts{Timeout: 15 * time.Second, MaxAttempts: 1, DisableMultiplexing: true})
	id := strings.TrimSpace(out.Text)
	back := err == nil && id != "" && id != boot && connectioncheck.Run(ctx, env, s) == nil && env.Functional(s)
	ref := handoff.Model("Server", s.ID)
	if !back && env.Now().Unix() < args.Deadline {
		err = d.Queue.Push(ctx, handoff.Job{Class: "App\\Jobs\\CheckServerAfterRebootJob", Args: handoff.Args{"server": ref, "bootId": boot, "deadline": args.Deadline}, Delay: 20 * time.Second})
		retry = err == nil
		return err
	}
	manual, err := json.Marshal(handoff.Args{"server": ref, "manual": true})
	if err != nil {
		return err
	}
	if err = checkPatches(ctx, d, manual); err != nil || !back {
		return err
	}
	enabled, err := imagescan.Enabled(ctx, d.DB, s.ID)
	if err != nil || !enabled {
		return err
	}
	return imagescan.RequestHostScan(ctx, env, s)
}
