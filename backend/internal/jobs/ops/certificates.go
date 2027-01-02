package ops

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/dbstart/certs"
	"app/internal/handoff"
	"app/internal/live"
)

func init() {
	live.Register("RegenerateSslCertJob", renewDatabaseCertificates, live.Options{Tries: 3, Backoff: []time.Duration{time.Minute}})
}

// renewDatabaseCertificates replaces the certificates of databases that end soon, or all of them with force.
func renewDatabaseCertificates(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Team              *handoff.ModelRef
		ServerID          *int64 `json:"server_id"`
		ForceRegeneration bool   `json:"force_regeneration"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if args.Team != nil {
		var found bool
		if err := d.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM teams WHERE id=$1)", args.Team.ID).Scan(&found); err != nil {
			return err
		}
		if !found {
			return live.ErrMissingModel
		}
	}
	env := d.ServerEnv()
	renewed, err := certs.Renew(ctx, env, args.ServerID, args.ForceRegeneration)
	if err != nil || len(renewed) == 0 || args.Team == nil {
		return err
	}
	return env.Notify(ctx, args.Team.ID, "SslExpirationNotification", handoff.Args{"resources": renewed})
}
