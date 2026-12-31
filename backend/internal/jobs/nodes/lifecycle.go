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
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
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
	if deleted, err := deletePreview(ctx, d, args); err != nil {
		return err
	} else if deleted {
		return live.Release(time.Second) // Each preview has the full time of the job.
	}
	return workload.Delete(ctx, d.Write, clusternode.Link(), args.WorkloadID, args.RequestedByID, args.DeleteFromCoolifyOnly, args.DeleteVolumes == nil || *args.DeleteVolumes)
}

// deletePreview deletes one preview of an application, with its volumes, so that no preview runs without its application. A preview that
// cannot be deleted stops the deletion.
func deletePreview(ctx context.Context, d *live.Deps, args deleteArgs) (bool, error) {
	var preview *models.NodeWorkload
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if preview, err = models.First[models.NodeWorkload](u.Ctx, "id", "preview_of_id=$1", args.WorkloadID); err != nil || preview == nil {
			return err
		}
		if _, err := models.Lock[models.NodeWorkload](u.Ctx, preview.ID); err != nil {
			return err
		}
		return nodebuild.CancelAll(u, preview.ID, "Cancelled because the application is deleted.")
	})
	if err != nil || preview == nil {
		return false, err
	}
	err = workload.Delete(ctx, d.Write, clusternode.Link(), preview.ID, args.RequestedByID, args.DeleteFromCoolifyOnly, true)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return false, &workload.Refusal{Message: "Preview " + preview.Name + ": " + refusal.Message}
	}
	return true, err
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
