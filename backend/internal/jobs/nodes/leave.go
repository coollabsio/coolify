package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodenetwork"
)

func init() {
	live.Register("CompleteNodeClusterLeaveJob", completeLeave, live.Options{
		Tries: 1, Timeout: 240 * time.Second, Unique: &live.Unique{ID: nodeKey, For: 5 * time.Minute},
	})
}

func completeLeave(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args nodeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	_, err := nodenetwork.CompletePending(ctx, d.Write, clusternode.Link(), args.NodeID)
	return err
}
