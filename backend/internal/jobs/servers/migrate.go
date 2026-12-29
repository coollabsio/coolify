package servers

import (
	"context"
	"encoding/json"
	"fmt"

	"app/internal/live"
	"app/internal/servertransfer"
)

func init() {
	live.Register("MigrateServerToInstanceJob", migrateServer, live.Options{Timeout: servertransfer.JobTimeout, Failed: migrationStopped, Unique: &live.Unique{
		ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			id, err := serverID(raw)
			return fmt.Sprint(id), err
		},
	}})
}

func transferOf(d *live.Deps, raw json.RawMessage) (*servertransfer.Transfer, error) {
	id, err := serverID(raw)
	if err != nil {
		return nil, err
	}
	var args struct{ TargetURL, TargetToken string }
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return &servertransfer.Transfer{Service: d.Write, Server: id, TargetURL: args.TargetURL, Token: args.TargetToken, Version: d.Instance.Version, Sleep: d.Remote.Sleep}, nil
}

// migrateServer moves a server to another Coolify instance.
func migrateServer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	if _, _, err := load(ctx, d, raw); err != nil {
		return err
	}
	transfer, err := transferOf(d, raw)
	if err != nil {
		return err
	}
	return transfer.Run(ctx)
}

func migrationStopped(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	transfer, err := transferOf(d, raw)
	if err != nil {
		return err
	}
	return transfer.Stopped(ctx, cause)
}
