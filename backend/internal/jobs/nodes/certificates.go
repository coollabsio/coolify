package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/workload"
)

func init() {
	live.Register("RenewNodeDatabaseSslCertificatesJob", renewDatabaseCertificates, live.Options{Tries: 1})
}

// renewDatabaseCertificates renews the certificates of cluster databases 30 days before they end, and tells the teams to deploy the
// databases. Coolify does not restart a database itself, so a second notice follows a week before the running certificate ends.
func renewDatabaseCertificates(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	env := d.ServerEnv()
	notify := func(databases map[int64][]int64) error {
		for team, ids := range databases {
			refs := make([]handoff.ModelRef, len(ids))
			for i, id := range ids {
				refs[i] = handoff.Model("NodeWorkload", id)
			}
			if err := env.Notify(ctx, team, "SslExpirationNotification", handoff.Args{"resources": refs}); err != nil {
				return err
			}
		}
		return nil
	}
	renewed, err := workload.RenewCertificates(ctx, env.Write)
	if err != nil {
		return err
	}
	if err := notify(renewed); err != nil {
		return err
	}
	ending, err := workload.RunningCertificatesEnding(ctx, env.Write, func(key string, ttl time.Duration) (bool, error) {
		return env.Cache.Add(ctx, key, "1", ttl)
	})
	if err != nil {
		return err
	}
	return notify(ending)
}
