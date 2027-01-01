package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodestack"
)

type stackArgs struct {
	StackID       int64  `json:"stackId"`
	RequestedByID *int64 `json:"requestedById"`
	DeleteVolumes *bool  `json:"deleteVolumes"` // Without it, also the volumes.
}

func init() {
	// Each run does one step of the deployment. A failed step runs again at the next minute, see nodestack.ContinueAll.
	live.Register("DeployNodeStackJob", deployStack, live.Options{Timeout: 11 * time.Minute, RetryUntil: 12 * time.Minute, MaxExceptions: 1})
	// It waits up to 30 minutes for a running deployment of a service.
	live.Register("DeleteNodeStackJob", deleteStack, live.Options{
		Timeout: 60 * time.Minute, RetryUntil: 30 * time.Minute, MaxExceptions: 1, Unique: &live.Unique{ID: stackKey, For: 91 * time.Minute}, Failed: deleteStackFailed,
	})
}

func stackKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args stackArgs
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.StackID, 10), err
}

func deployStack(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args stackArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := nodestack.Advance(ctx, d.Write, clusternode.Link(), args.StackID)
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return live.Release(5 * time.Second) // Another step runs and may not see what just ended.
	}
	return err
}

func deleteStack(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args stackArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	wait, err := nodestack.Delete(ctx, d.Write, clusternode.Link(), args.StackID, args.RequestedByID, args.DeleteVolumes == nil || *args.DeleteVolumes)
	if err == nil && wait {
		return live.Release(15 * time.Second)
	}
	return err
}

func deleteStackFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args stackArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodestack.DeleteStopped(ctx, d.Write, args.StackID, cause)
}
