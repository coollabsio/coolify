package servers

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/connectioncheck"
	"app/internal/live"
)

func init() {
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
