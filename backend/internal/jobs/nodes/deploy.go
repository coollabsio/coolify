package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/workload"
)

type operationArgs struct {
	OperationID int64 `json:"operationId"`
}

func init() {
	// A second try sends the same entry of the set again, so nothing runs two times.
	live.Register("DeployNodeWorkloadJob", deployWorkload, live.Options{
		Timeout: 15 * time.Minute, RetryUntil: 20 * time.Minute, MaxExceptions: 3, Backoff: []time.Duration{10 * time.Second}, Failed: deployFailed,
	})
}

func deployWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := workload.Run(ctx, d.Write, clusternode.Link(), args.OperationID)
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return live.Release(15 * time.Second) // A killed worker leaves the lock of the set for some minutes.
	}
	return err
}

func deployFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return workload.JobStopped(ctx, d.Write, args.OperationID)
}
