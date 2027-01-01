package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"app/internal/live"
	"app/internal/nodescale"
)

type removeReplicaArgs struct {
	WorkloadID    int64  `json:"workloadId"`
	NodeID        int64  `json:"nodeId"`
	RequestedByID *int64 `json:"requestedById"`
	Instance      int64  `json:"instance"`
}

func init() {
	// The job waits in the queue while another replica deploys, and runs until its retryUntil of 45 minutes.
	live.Register("RemoveNodeWorkloadReplicaJob", removeReplica, live.Options{
		Timeout: 15 * time.Minute, RetryUntil: 45 * time.Minute, Backoff: []time.Duration{10 * time.Second},
		Unique: &live.Unique{ID: removeReplicaKey, For: time.Hour},
	})
}

func removeReplicaKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args removeReplicaArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", args.WorkloadID, args.NodeID, args.Instance), nil
}

func removeReplica(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args removeReplicaArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	wait, err := nodescale.RemoveReplica(ctx, d.Write, args.WorkloadID, args.NodeID, args.RequestedByID, args.Instance)
	if err != nil {
		return err
	}
	if wait {
		return live.Release(10 * time.Second)
	}
	return nil
}
