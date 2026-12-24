package ops

import (
	"context"
	"encoding/json"

	"app/internal/live"
	"app/internal/logdrain"
)

func init() {
	live.RegisterAction(`Server\StartLogDrain`, startLogDrain)
	live.RegisterAction(`Server\StopLogDrain`, stopLogDrain)
}

func startLogDrain(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return logdrain.Start(ctx, env, server)
}

func stopLogDrain(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return logdrain.Stop(ctx, env, server)
}
