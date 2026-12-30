package nodes

import (
	"context"
	"encoding/json"
	"time"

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
	return waitForSet(workload.Run(ctx, d.Write, clusternode.Link(), args.OperationID))
}

func deployFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return workload.JobStopped(ctx, d.Write, args.OperationID)
}
