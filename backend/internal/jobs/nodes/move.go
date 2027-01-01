package nodes

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodemove"
)

func init() {
	live.Register("MoveNodeWorkloadJob", moveWorkload, live.Options{
		Tries: 1, Timeout: 6 * time.Hour, Failed: moveWorkloadFailed,
	})
	live.Register("CleanUpNodeWorkloadMoveJob", cleanupWorkloadMove, live.Options{
		Tries: 1, Timeout: 15 * time.Minute,
		Unique: &live.Unique{ID: cleanupMoveKey, For: 16 * time.Minute},
	})
}

func moveWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodemove.Run(ctx, d.Write, clusternode.Link(), args.OperationID)
}

func moveWorkloadFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodemove.Failed(ctx, d.Write, clusternode.Link(), args.OperationID)
}

func cleanupWorkloadMove(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodemove.CleanUpStopped(ctx, d.Write, clusternode.Link(), args.OperationID)
}

func cleanupMoveKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args operationArgs
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.OperationID, 10), err
}
