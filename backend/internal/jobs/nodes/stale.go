package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodeadmin"
	"app/internal/nodemove"
	"app/internal/workload"
)

func init() {
	live.Register("RecoverStaleNodeOperationsJob", recoverStale, live.Options{Tries: 1, Timeout: 30 * time.Minute, Unique: &live.Unique{For: 31 * time.Minute}})
}

func recoverStale(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return errors.Join(workload.RecoverStale(ctx, d.Write, clusternode.Link()), nodemove.RecoverStale(ctx, d.Write, clusternode.Link()),
		nodeadmin.EndStaleImageCleanups(ctx, d.Write))
}
