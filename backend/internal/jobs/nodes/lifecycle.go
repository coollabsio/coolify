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
	"app/internal/workload"
)

type deleteArgs struct {
	WorkloadID            int64  `json:"workloadId"`
	RequestedByID         *int64 `json:"requestedById"`
	DeleteFromCoolifyOnly bool   `json:"deleteFromCoolifyOnly"`
	DeleteVolumes         *bool  `json:"deleteVolumes"` // Without it, also the volumes.
	LeftStack             bool   `json:"leftStack"`     // The Compose file of its stack does not have the service any more.
}

func init() {
	live.Register("ManageNodeWorkloadJob", manageWorkload, live.Options{
		Timeout: 15 * time.Minute, RetryUntil: 20 * time.Minute, MaxExceptions: 1, Failed: manageFailed,
	})
	// It waits up to 30 minutes for a running deployment.
	live.Register("DeleteNodeWorkloadJob", deleteWorkload, live.Options{
		Timeout: 15 * time.Minute, RetryUntil: 30 * time.Minute, MaxExceptions: 1, Unique: &live.Unique{ID: deleteKey, For: 46 * time.Minute}, Failed: deleteFailed,
	})
}

func manageWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return waitForSet(workload.Manage(ctx, d.Write, clusternode.Link(), args.OperationID))
}

func manageFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return workload.ChangeStopped(ctx, d.Write, args.OperationID)
}

func deleteKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args deleteArgs
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.WorkloadID, 10), err
}

func deleteWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args deleteArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if args.LeftStack {
		if returned, err := nodestack.HasService(ctx, d.Write, args.WorkloadID); err != nil || returned {
			return err
		}
	}
	if !args.DeleteFromCoolifyOnly {
		active, err := workload.HasActiveOperation(ctx, d.Write, args.WorkloadID)
		if err != nil {
			return err
		}
		if active {
			return live.Release(15 * time.Second)
		}
	}
	return workload.Delete(ctx, d.Write, clusternode.Link(), args.WorkloadID, args.RequestedByID, args.DeleteFromCoolifyOnly, args.DeleteVolumes == nil || *args.DeleteVolumes)
}

func deleteFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args deleteArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return workload.DeleteStopped(ctx, d.Write, args.WorkloadID, cause)
}

// waitForSet runs the job again when a killed worker left the lock of the set, which stays for some minutes.
func waitForSet(err error) error {
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return live.Release(15 * time.Second)
	}
	return err
}
