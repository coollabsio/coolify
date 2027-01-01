package workload

import (
	"context"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/phptime"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	statusProgressing = "progressing"
	statusHealthy     = "healthy"
	statusFailed      = "failed"

	keptLines = 50 // The deployment log has the last lines of Sentinel.
)

var statusNames = map[controlv1.WorkloadStatusValue]string{
	controlv1.WorkloadStatusValue_WORKLOAD_STATUS_VALUE_PROGRESSING: statusProgressing,
	controlv1.WorkloadStatusValue_WORKLOAD_STATUS_VALUE_HEALTHY:     statusHealthy,
	controlv1.WorkloadStatusValue_WORKLOAD_STATUS_VALUE_FAILED:      statusFailed,
	controlv1.WorkloadStatusValue_WORKLOAD_STATUS_VALUE_STOPPED:     stopped,
	controlv1.WorkloadStatusValue_WORKLOAD_STATUS_VALUE_REMOVED:     removed,
}

// StoreStatus stores a status event of Sentinel, and moves the deployment that it belongs to. It is the clusternode.StoreStatus of
// the server. Sentinel sends an event again until it gets the answer, so a second one changes nothing. A status of a workload that
// is not on this Node, or that belongs to an older revision, changes nothing either.
func StoreStatus(u *apiwrite.Unit, node *models.Node, status *controlv1.WorkloadStatus) error {
	return storeStatus(u, node.ID, status, true)
}

// storeStatuses stores the last statuses that the answer to a set has. An event of them can have been lost.
func storeStatuses(ctx context.Context, s *apiwrite.Service, node int64, statuses []*controlv1.WorkloadStatus) error {
	for _, status := range statuses {
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error { return storeStatus(u, node, status, false) }); err != nil {
			return err
		}
	}
	return nil
}

func storeStatus(u *apiwrite.Unit, nodeID int64, status *controlv1.WorkloadStatus, event bool) error {
	value := statusNames[status.Status]
	node, err := models.Lock[models.Node](u.Ctx, nodeID)
	if err != nil || node == nil || value == "" {
		return err
	}
	uuid, instance := splitSetID(status.WorkloadId)
	workload, err := models.FirstOwned[models.NodeWorkload](u.Ctx, node.TeamID, "", "uuid=$2", uuid)
	if err != nil || workload == nil {
		return err
	}
	placed, err := placements(u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node.ID, workload.ID, instance)
	if err != nil || len(placed) == 0 {
		return err
	}
	revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", "uuid=$1 AND node_workload_id=$2", status.RevisionId, workload.ID)
	if err != nil {
		return err
	}
	var operation *models.NodeOperation
	if value == removed {
		// This status has no operation ID, because the entry is gone.
		if operation, err = activeOperation(u.Ctx, node.ID, workload.ID, instance); err != nil {
			return err
		}
		if operation != nil && operationAction(operation) != actionRemove {
			operation = nil
		}
	} else if status.OperationId != "" {
		if operation, err = models.Load[models.NodeOperation](u.Ctx, "uuid=$1 AND node_id=$2 AND node_workload_id=$3", status.OperationId, node.ID, workload.ID); err != nil {
			return err
		}
	}
	at := time.UnixMilli(status.ObservedAtUnixMs).UTC().Truncate(time.Second) // As precise as the column.
	reason := clusternode.Limit(remote.Redact(status.Reason, nil, nil), 2000)

	if revision != nil {
		if err := storeEntryStatus(u, node.ID, workload.ID, instance, revision.ID, operation, value, reason, at); err != nil {
			return err
		}
		if status.Autonomous && status.EventId != "" {
			created, err := storeEvent(u.Ctx, node.ID, workload.ID, revision.ID, clusternode.Limit(status.EventId, 255), value, reason, at)
			if err != nil {
				return err
			}
			if created && value == statusFailed { // The job checks after two minutes that it is still so.
				u.Dispatch(handoff.Job{Class: `App\Jobs\NotifyNodeWorkloadStoppedJob`, Args: handoff.Args{"nodeId": node.ID, "workloadId": workload.ID, "instance": instance}})
			}
		}
	}
	moved := false
	if operation != nil && (operation.CommandType == deployCommand || operation.CommandType == lifecycleCommand) {
		if moved, err = follow(u, operation, value, reason, clusternode.Limit(status.RuntimeId, 128), at); err != nil {
			return err
		}
	}
	if value != statusProgressing && (event || moved) {
		u.Dispatch(clusternode.ContainersJob(node.ID, true))
	}
	return nil
}

func storeEntryStatus(u *apiwrite.Unit, node, workload, instance, revision int64, operation *models.NodeOperation, value, reason string, at time.Time) error {
	entry, err := models.Load[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node, workload, instance)
	if err != nil || entry == nil || entry.NodeWorkloadRevisionID != revision || entry.StatusAt != nil && at.Before(*entry.StatusAt) {
		return err
	}
	// A new deployment of the same revision has another operation. The end of the earlier one is not its status.
	if operation != nil && (entry.NodeOperationID == nil || *entry.NodeOperationID != operation.ID) {
		return nil
	}
	return models.UpdateQuietly(u.Ctx, entry, apiwrite.M("status", value, "status_reason", optional(reason), "status_at", at))
}

// storeEvent records what Sentinel did without an operation, for example a start after a crash.
func storeEvent(ctx context.Context, node, workload, revision int64, id, value, reason string, at time.Time) (created bool, err error) {
	stored, err := models.Exists[models.NodeWorkloadEvent](ctx, "event_id=$1", id)
	if err != nil || stored {
		return false, err
	}
	_, err = models.Create[models.NodeWorkloadEvent](ctx, apiwrite.M("node_id", node, "node_workload_id", workload, "node_workload_revision_id", revision,
		"event_id", id, "status", value, "reason", optional(reason), "observed_at", at))
	return err == nil, err
}

// follow adds a line to the log of the operation and moves the operation. The caller holds the lock of the Node.
func follow(u *apiwrite.Unit, operation *models.NodeOperation, value, reason, runtime string, at time.Time) (moved bool, err error) {
	if clusternode.Final(operation.Status) || operation.Status == clusternode.Queued {
		return false, nil
	}
	result := object(operation.Result)
	lines, _ := result.Get("sentinel_events").([]any)
	moment := phptime.ISO(at)
	if slices.ContainsFunc(lines, func(line any) bool {
		stored, ok := line.(*apiwrite.Map)
		return ok && stored.Get("at") == any(moment) && stored.Get("status") == any(value) && stored.Get("reason") == any(reason)
	}) {
		return false, nil
	}
	lines = append(slices.Clone(lines), apiwrite.M("at", moment, "status", value, "reason", reason))
	result.Set("sentinel_events", lines[max(0, len(lines)-keptLines):])
	if runtime != "" {
		result.Set("runtime_id", runtime)
	}

	done := statusHealthy
	switch operationAction(operation) {
	case actionStop:
		done = stopped
	case actionRemove:
		done = removed
	}
	switch value {
	case done:
		if operation.Status == clusternode.Running {
			if _, err := clusternode.Transition(u, operation.ID, clusternode.Verifying, nil); err != nil {
				return false, err
			}
		}
		return true, finish(u, operation.ID, clusternode.Succeeded, apiwrite.M("result", result))
	case statusFailed:
		if reason == "" {
			reason = "Sentinel could not start the container."
		}
		return true, finish(u, operation.ID, clusternode.Failed, apiwrite.M("result", result, "error", reason))
	case statusProgressing:
		to := []string{}
		switch operation.Status {
		case clusternode.Uncertain:
			to = append(to, clusternode.Dispatched, clusternode.Running)
		case clusternode.Dispatched:
			to = append(to, clusternode.Running)
		}
		if runtime != "" && operation.Status != clusternode.Verifying {
			to = append(to, clusternode.Verifying)
		}
		for _, state := range to {
			columns := apiwrite.M()
			if state == clusternode.Dispatched { // The same dispatch goes on.
				columns = apiwrite.M("attempt_count", operation.AttemptCount, "dispatched_at", plain(operation.DispatchedAt))
			}
			if _, err := clusternode.Transition(u, operation.ID, state, columns); err != nil {
				return false, err
			}
		}
		moved = len(to) > 0
	}
	stored, err := models.Lock[models.NodeOperation](u.Ctx, operation.ID)
	if err != nil || stored == nil {
		return moved, err
	}
	return moved, models.Update(u.Ctx, stored, apiwrite.M("result", result))
}
