package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/clustermovedata"
	"app/internal/live"
)

func init() {
	live.Register("CheckClusterMoveForwardsJob", checkClusterMoveForwards, live.Options{
		Tries: 1, Timeout: 10 * time.Minute, Unique: &live.Unique{For: 10 * time.Minute},
	})
}

// checkClusterMoveForwards is CheckClusterMoveForwardsJob::handle(): starts the forward from the
// v4 proxy of completed moves that have none, and ends each forward when the move is no longer active,
// its v4 resource is gone, or its domains resolve only to the ingress Nodes of the cluster.
func checkClusterMoveForwards(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return clustermovedata.CheckForwards(ctx, d.Write)
}
