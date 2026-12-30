package servers

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/apiwrite"
	"app/internal/connectioncheck"
	"app/internal/live"
)

func init() {
	live.Register("CheckRestoredServerIpJob", checkRestoredIP, live.Options{Tries: 1, Timeout: time.Minute})
	live.Register("ServerConnectionCheckJob", checkConnection, live.Options{
		Tries: 1, Timeout: time.Minute, Overlap: oneAtATime("server-connection-check-", 90*time.Second),
	})
}

func checkConnection(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return connectioncheck.Run(ctx, env, server)
}

func checkRestoredIP(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, s, err := load(ctx, d, raw)
	if err != nil || s.IsTransferredAway() || s.Settings.ForceDisabled {
		return err
	}
	if err = connectioncheck.Run(ctx, env, s); err != nil {
		return err
	}
	if !s.Settings.Reachable || s.Unreachable > 0 {
		return env.Save(ctx, d.DB, s, apiwrite.M("validation_logs", "Coolify restored the previous IP address of this server when the subscription was paid again, but cannot connect to it. If the server has a new IP address, enter it and validate again."), nil)
	}
	return nil
}
