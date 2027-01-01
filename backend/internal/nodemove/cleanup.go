package nodemove

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/workload"
	"app/models"
)

// CleanUp is MoveNodeWorkloadJob::cleanUp(): it undoes a failed move from the checkpoints in its
// result. A move without volume data only releases the target placement. A stateful move that
// did not reach the target deployment rolls back: target container removed, volumes back on the
// source, target data deleted (or kept as a retained copy when a service started on the target),
// source started again. It is idempotent.
func CleanUp(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	ctx = s.Context(ctx)
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	if !apiwrite.Bool(result.Get("stateful")) {
		if err := releaseTarget(ctx, s, link, operation); err != nil {
			return err
		}
		return restoreRunning(ctx, s, operation, nil)
	}
	if apiwrite.Bool(result.Get("cleaned_up")) {
		return nil
	}
	source, err := loadNode(ctx, s, operation.NodeID)
	if err != nil {
		return err
	}
	if source == nil {
		return errors.New("the source server no longer exists")
	}
	group, err := loadGroup(ctx, s, operation, source)
	if err != nil {
		return err
	}
	defer func() { _ = restoreRunning(context.WithoutCancel(ctx), s, operation, group) }()
	if err := stopTransferService(ctx, s, link, operationID, source); err != nil {
		return err
	}
	result = resultOf(operation)
	if apiwrite.Bool(result.Get("target_ready")) {
		detachedTraffic := false
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			if source.NodeClusterID != nil {
				if _, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID); err != nil {
					return err
				}
			}
			for _, item := range group {
				result, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM node_workload_nodes WHERE node_id=$1 AND node_workload_id=$2 AND instance=1", source.ID, item.workload.ID)
				if err != nil {
					return err
				}
				if rows, _ := result.RowsAffected(); rows > 0 {
					routed, err := receivedClusterTraffic(u.Ctx, item.workload)
					if err != nil {
						return err
					}
					detachedTraffic = detachedTraffic || routed
				}
			}
			if detachedTraffic && source.NodeClusterID != nil {
				cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *source.NodeClusterID)
				if err != nil {
					return err
				}
				if cluster != nil {
					if _, err := nodenetwork.Queue(u, cluster.ID); err != nil {
						return err
					}
				}
			}
			return checkpointUnit(u, operationID, apiwrite.M("cleaned_up", true))
		}); err != nil {
			return err
		}
		return restoreRunning(ctx, s, operation, group)
	}

	target, err := loadTarget(ctx, s, operation, source)
	if err != nil {
		return err
	}
	uuids := stringList(result.Get("volume_uuids"))
	names := make([]string, len(uuids))
	for i, uuid := range uuids {
		names[i] = "coolify-vol-" + uuid
	}
	volumeIDs, err := volumeIDsByUUID(ctx, s, source.TeamID, uuids)
	if err != nil {
		return err
	}
	notes := apiwrite.M()

	// 1. The target container must be gone before its volumes can be deleted.
	targetClean := true
	removedAny := false
	if target != nil && apiwrite.Bool(result.Get("target_attached")) {
		for _, item := range group {
			if item.revision == nil {
				continue
			}
			deployed, err := targetDeployed(ctx, s, operation, target, item.workload.ID)
			if err != nil {
				return err
			}
			if !deployed {
				continue
			}
			placed, err := targetHasPlacement(ctx, s, target.ID, item.workload.ID)
			if err != nil {
				return err
			}
			if !placed {
				continue
			}
			removedAny = true
			removed := false
			note := ""
			deadline := nowOf(s).Add(5 * time.Minute)
			removal, err := runLifecycle(ctx, s, link, target.ID, item.workload.ID, item.revision.ID, "remove", operation.RequestedByID, nil, deadline, operationID)
			if err != nil {
				note = "failed: " + limit(err.Error(), 500)
			} else if removal == nil {
				note = "failed: the removal operation no longer exists"
			} else if removal.Status == clusternode.Succeeded {
				removed = true
				note = "removed"
			} else if removal.Error != nil {
				note = "failed: " + limit(*removal.Error, 500)
			} else {
				note = "failed: the removal did not succeed"
			}
			targetClean = targetClean && removed
			if len(group) > 1 {
				existing, _ := notes.Get("target_removal").(*apiwrite.Map)
				if existing == nil {
					existing = apiwrite.M()
				}
				existing.Set(item.workload.UUID, note)
				notes.Set("target_removal", existing)
			} else {
				notes.Set("target_removal", note)
			}
		}
		if removedAny {
			if err := checkpoint(ctx, s, operationID, apiwrite.M("target_removed", targetClean)); err != nil {
				return err
			}
			result.Set("target_removed", targetClean)
		}
	}

	// 2. The source is the authority again when the volumes had switched.
	if apiwrite.Bool(result.Get("switched")) && target != nil {
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			ids := append([]int64(nil), volumeIDs...)
			slices.Sort(ids)
			for _, id := range ids {
				if _, err := models.Lock[models.NodeVolume](u.Ctx, id); err != nil {
					return err
				}
			}
			if len(ids) > 0 {
				if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE node_volumes SET node_id=$1, updated_at=$2 WHERE id=ANY($3) AND node_id=$4",
					source.ID, phptime.DateTime(u.Now()), ids, target.ID); err != nil {
					return err
				}
				if _, err := models.DeleteWhere[models.NodeVolumeCopy](u.Ctx,
					"node_volume_id=ANY($1) AND podman_name IS NULL AND node_id=$2", ids, source.ID); err != nil {
					return err
				}
				for _, id := range ids {
					if err := upsertCopy(u, id, target.ID, stateReceiving, nil, false); err != nil {
						return err
					}
				}
			}
			return checkpointUnit(u, operationID, apiwrite.M("switched_back", true))
		})
		if err != nil {
			return err
		}
		result.Set("switched", false)
	}

	// 3. Delete the partial target data, or keep it for the hourly cleanup or as a retained copy.
	if target != nil && apiwrite.Bool(result.Get("receive_started")) && len(volumeIDs) > 0 {
		copies, err := copiesOn(ctx, s, volumeIDs, target.ID, stateReceiving)
		if err != nil {
			return err
		}
		started, err := targetStarted(ctx, s, operation, target, group)
		if err != nil {
			return err
		}
		if started {
			after := nowOf(s).Add(retainSourceDays * 24 * time.Hour)
			if err := updateCopies(ctx, s, copies, stateRetained, &after, true); err != nil {
				return err
			}
			notes.Set("target_volumes", "retained")
		} else if !targetClean {
			improper := errors.New("the target container was not removed")
			_ = updateCopies(ctx, s, copies, stateRetained, ptrTime(nowOf(s)), false)
			notes.Set("target_volumes", "kept for the hourly cleanup: "+limit(improper.Error(), 500))
		} else {
			err := deleteVolumes(ctx, link, target, names)
			if err != nil {
				_ = updateCopies(ctx, s, copies, stateRetained, ptrTime(nowOf(s)), false)
				notes.Set("target_volumes", "kept for the hourly cleanup: "+limit(err.Error(), 500))
			} else {
				if err := deleteCopies(ctx, s, copies); err != nil {
					return err
				}
				notes.Set("target_volumes", "deleted")
			}
		}
	}

	// 4. Start the source again if the move stopped it. The workload must be desired to run
	// before the desired set sends its entries, because a removal above sets it to removed.
	if err := restoreRunning(ctx, s, operation, group); err != nil {
		return err
	}
	stoppedIDs := int64List(result.Get("source_stopped_ids"))
	if len(stoppedIDs) == 0 && apiwrite.Bool(result.Get("source_stopped")) && operation.NodeWorkloadID != nil {
		stoppedIDs = []int64{*operation.NodeWorkloadID}
	}
	for _, item := range deployOrder(ctx, group) {
		if item.revision == nil || !slices.Contains(stoppedIDs, item.workload.ID) {
			continue
		}
		state := ""
		deadline := nowOf(s).Add(5 * time.Minute)
		start, err := runLifecycle(ctx, s, link, source.ID, item.workload.ID, item.revision.ID, "start", operation.RequestedByID, nil, deadline, operationID)
		if err != nil {
			state = "failed: " + limit(err.Error(), 500)
		} else if start == nil {
			state = "failed: the start operation no longer exists"
		} else {
			state = start.Status
		}
		if previous, ok := notes.Get("source_start").(string); !ok || previous == "succeeded" {
			notes.Set("source_start", state)
		}
	}
	if err := checkpoint(ctx, s, operationID, apiwrite.M("rollback", notes)); err != nil {
		return err
	}
	if err := releaseTarget(ctx, s, link, operation); err != nil {
		return err
	}
	if err := checkpoint(ctx, s, operationID, apiwrite.M("cleaned_up", true)); err != nil {
		return err
	}
	return restoreRunning(ctx, s, operation, group)
}

func ptrTime(at time.Time) *time.Time { return &at }

// CleanUpStopped is CleanUpNodeWorkloadMoveJob::handle(): it rolls back a stateful move whose
// worker stopped, then fails the move.
func CleanUpStopped(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	ctx = s.Context(ctx)
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil || clusternode.Final(operation.Status) {
		return err
	}
	if err := CleanUp(ctx, s, link, operationID); err != nil {
		return err
	}
	current, err := loadOperation(ctx, s, operationID)
	if err != nil || current == nil || clusternode.Final(current.Status) {
		return err
	}
	summary, err := RollbackSummary(ctx, s, current)
	if err != nil {
		return err
	}
	return transition(ctx, s, operationID, clusternode.Failed, apiwrite.M("error", limit("The move stopped before completion."+summary, 2000)))
}

// Failed is MoveNodeWorkloadJob::failed(): it rolls back a move whose worker stopped. A stateful
// move is rolled back by CleanUpNodeWorkloadMoveJob, which fails it when done; another move is
// rolled back and failed here.
func Failed(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	ctx = s.Context(ctx)
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	if apiwrite.Bool(result.Get("stateful")) && !clusternode.Final(operation.Status) {
		queued := false
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			locked, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
			if err != nil || locked == nil || clusternode.Final(locked.Status) {
				return err
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\CleanUpNodeWorkloadMoveJob`, Args: handoff.Args{"operationId": operationID}})
			queued = true
			return nil
		})
		if err != nil || queued {
			return err
		}
	}
	if err := CleanUp(ctx, s, link, operationID); err != nil {
		return err
	}
	current, err := loadOperation(ctx, s, operationID)
	if err != nil || current == nil || clusternode.Final(current.Status) {
		return err
	}
	return transition(ctx, s, operationID, clusternode.Failed, apiwrite.M("error", "The workload move worker stopped before completion."))
}

// RollbackSummary is MoveNodeWorkloadJob::rollbackSummary(): the text that a failed stateful
// move adds to its error after CleanUp.
func RollbackSummary(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation) (string, error) {
	ctx = s.Context(ctx)
	if operation == nil {
		return "", nil
	}
	fresh, err := loadOperation(ctx, s, operation.ID)
	if err != nil {
		return "", err
	}
	if fresh == nil {
		return "", nil
	}
	result := resultOf(fresh)
	if !apiwrite.Bool(result.Get("stateful")) || apiwrite.Bool(result.Get("target_ready")) {
		return "", nil
	}
	kind := "application"
	if fresh.NodeWorkloadID != nil {
		w, err := models.First[models.NodeWorkload](s.Context(ctx), "", "id=$1", *fresh.NodeWorkloadID)
		if err != nil {
			return "", err
		}
		if w != nil && workload.IsDatabase(w) {
			kind = "database"
		}
	}
	targetName := ""
	if value := requestOf(fresh).Get("target_node_uuid"); value != nil {
		n, err := models.First[models.Node](s.Context(ctx), "", "uuid=$1", apiwrite.String(value))
		if err != nil {
			return "", err
		}
		if n != nil {
			targetName = n.Name
		}
	}
	retained := ""
	rollback, _ := result.Get("rollback").(*apiwrite.Map)
	if rollback != nil && apiwrite.String(rollback.Get("target_volumes")) == "retained" {
		name := targetName
		if name == "" {
			name = "of the target"
		}
		to := targetName
		if to == "" {
			to = "that server"
		}
		retained = " The data on server " + name + " may contain writes from the start there, so it is kept as a retained copy for " +
			fmt.Sprint(retainSourceDays) + " days (Storage > Retained copies). Delete it there before you move the " + kind + " to " + to + " again."
	}
	start := "succeeded"
	if rollback != nil {
		if value, ok := rollback.Get("source_start").(string); ok {
			start = value
		}
	}
	base := ""
	switch {
	case strings.HasPrefix(start, "failed"):
		base = " The volumes stay on the source server, but the " + kind + " could not be started there. Start it again."
	case apiwrite.Bool(result.Get("source_stopped")):
		base = " The volumes stay on the source server, and the " + kind + " was started there again."
	default:
		base = " The volumes stay on the source server."
	}
	return base + retained, nil
}

// RecoverStale closes move operations that no worker updates any more.
func RecoverStale(ctx context.Context, s *apiwrite.Service, link nodelink.Link) error {
	ctx = s.Context(ctx)
	var stale []*models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		cutoff := u.Now().Add(-operationStaleAfter)
		operations, err := models.List[models.NodeOperation](u.Ctx, "id",
			"command_type=$1 AND status IN ('queued','dispatched','running','verifying','uncertain')", Command)
		if err != nil {
			return err
		}
		for _, operation := range operations {
			if operation.UpdatedAt != nil && operation.UpdatedAt.Before(cutoff) {
				stale = append(stale, operation)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, operation := range stale {
		result := resultOf(operation)
		if apiwrite.Bool(result.Get("stateful")) {
			if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
				locked, err := models.Lock[models.NodeOperation](u.Ctx, operation.ID)
				if err != nil || locked == nil || clusternode.Final(locked.Status) {
					return err
				}
				if err := models.Update(u.Ctx, locked, apiwrite.M("updated_at", u.Now())); err != nil {
					return err
				}
				u.Dispatch(handoff.Job{Class: `App\Jobs\CleanUpNodeWorkloadMoveJob`, Args: handoff.Args{"operationId": locked.ID}})
				return nil
			}); err != nil {
				failures = append(failures, err)
			}
			continue
		}
		failed := false
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			locked, err := models.Lock[models.NodeOperation](u.Ctx, operation.ID)
			if err != nil || locked == nil || clusternode.Final(locked.Status) {
				return err
			}
			if _, err := clusternode.Transition(u, operation.ID, clusternode.Failed, apiwrite.M("error", RecoveryError)); err != nil {
				return err
			}
			failed = true
			return nil
		})
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if failed {
			if err := CleanUp(ctx, s, link, operation.ID); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func loadGroup(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation, source *models.Node) ([]member, error) {
	var group []member
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		group, err = movingGroup(u.Ctx, operation, source)
		return err
	})
	return group, err
}

func loadTarget(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation, source *models.Node) (*models.Node, error) {
	var target *models.Node
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.Node](u.Ctx, "", "uuid=$1 AND team_id=$2",
			apiwrite.String(requestOf(operation).Get("target_node_uuid")), source.TeamID)
		target = found
		return err
	})
	return target, err
}

func stringList(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text := apiwrite.String(item); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func int64List(value any) []int64 {
	items, _ := value.([]any)
	out := make([]int64, 0, len(items))
	for _, item := range items {
		if number := apiwrite.Int(item); number != 0 {
			out = append(out, number)
		}
	}
	return out
}

func volumeIDsByUUID(ctx context.Context, s *apiwrite.Service, team int64, uuids []string) ([]int64, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	var ids []int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		ids, err = models.Pluck[models.NodeVolume, int64](u.Ctx, "id", "id", "team_id=$1 AND uuid=ANY($2)", team, uuids)
		return err
	})
	return ids, err
}

func copiesOn(ctx context.Context, s *apiwrite.Service, volumeIDs []int64, nodeID int64, state string) ([]*models.NodeVolumeCopy, error) {
	var copies []*models.NodeVolumeCopy
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		copies, err = models.List[models.NodeVolumeCopy](u.Ctx, "id",
			"node_volume_id=ANY($1) AND podman_name IS NULL AND node_id=$2 AND state=$3", volumeIDs, nodeID, state)
		return err
	})
	return copies, err
}

func updateCopies(ctx context.Context, s *apiwrite.Service, copies []*models.NodeVolumeCopy, state string, deleteAfter *time.Time, kept bool) error {
	if len(copies) == 0 {
		return nil
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, copy := range copies {
			locked, err := models.Lock[models.NodeVolumeCopy](u.Ctx, copy.ID)
			if err != nil || locked == nil {
				continue
			}
			var deleteValue any
			if deleteAfter != nil {
				deleteValue = *deleteAfter
			}
			values := apiwrite.M("state", state, "delete_after", deleteValue)
			if kept {
				values.Set("kept_from_failed_move", true)
			}
			if err := models.Update(u.Ctx, locked, values); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteCopies(ctx context.Context, s *apiwrite.Service, copies []*models.NodeVolumeCopy) error {
	if len(copies) == 0 {
		return nil
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, copy := range copies {
			if _, err := models.DeleteWhere[models.NodeVolumeCopy](u.Ctx, "id=$1", copy.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func targetDeployed(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation, target *models.Node, workloadID int64) (bool, error) {
	if operation.CreatedAt != nil {
		found, err := exists[models.NodeOperation](ctx, s,
			"node_id=$1 AND node_workload_id=$2 AND command_type='workload.deploy.v1' AND created_at>=$3",
			target.ID, workloadID, phptime.DateTime(*operation.CreatedAt))
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return exists[models.NodeContainer](ctx, s, "node_id=$1 AND node_workload_id=$2 AND is_managed", target.ID, workloadID)
}

func targetStarted(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation, target *models.Node, group []member) (bool, error) {
	if operation.CreatedAt == nil {
		return false, nil
	}
	ids := make([]int64, len(group))
	for i, item := range group {
		ids[i] = item.workload.ID
	}
	var operations []*models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		operations, err = models.List[models.NodeOperation](u.Ctx, "id",
			"node_id=$1 AND node_workload_id=ANY($2) AND command_type='workload.deploy.v1' AND created_at>=$3",
			target.ID, ids, phptime.DateTime(*operation.CreatedAt))
		return err
	})
	if err != nil {
		return false, err
	}
	for _, deployed := range operations {
		if deployed.Status == clusternode.Succeeded || deployed.Status == clusternode.Running || deployed.Status == clusternode.Verifying ||
			deployed.Status == clusternode.Uncertain || deployed.Status == clusternode.Dispatched {
			return true, nil
		}
		result := resultOf(deployed)
		verification, _ := result.Get("verification").(*apiwrite.Map)
		if verification != nil {
			state := apiwrite.String(verification.Get("state"))
			if state == "running" || state == "exited" {
				return true, nil
			}
		}
		if apiwrite.String(result.Get("runtime_id")) != "" {
			return true, nil
		}
		if events, _ := result.Get("sentinel_events").([]any); len(events) > 0 {
			return true, nil
		}
	}
	// A container on the target proves that a service of the group started there.
	for _, item := range group {
		started, err := exists[models.NodeContainer](ctx, s, "node_id=$1 AND node_workload_id=$2 AND is_managed", target.ID, item.workload.ID)
		if err != nil {
			return false, err
		}
		if started {
			return true, nil
		}
	}
	return false, nil
}

// releaseTarget is MoveNodeWorkloadJob::releaseTarget(): it detaches the target placement that
// the move attached before the target became ready, and removes the target container if one ran.
func releaseTarget(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operation *models.NodeOperation) error {
	operation, err := loadOperation(ctx, s, operation.ID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	if !apiwrite.Bool(result.Get("target_attached")) || apiwrite.Bool(result.Get("target_ready")) || operation.NodeWorkloadID == nil {
		return nil
	}
	source, err := loadNode(ctx, s, operation.NodeID)
	if err != nil || source == nil {
		return err
	}
	target, err := loadTarget(ctx, s, operation, source)
	if err != nil || target == nil {
		return err
	}
	attached := int64List(result.Get("target_attached_ids"))
	if len(attached) == 0 {
		attached = []int64{*operation.NodeWorkloadID}
	}
	group, err := loadGroup(ctx, s, operation, source)
	if err != nil {
		return err
	}
	released := false
	for _, item := range group {
		if !slices.Contains(attached, item.workload.ID) {
			continue
		}
		placed, err := targetHasPlacement(ctx, s, target.ID, item.workload.ID)
		if err != nil {
			return err
		}
		if !apiwrite.Bool(result.Get("target_removed")) && placed && item.revision != nil {
			if err := queueTargetRemoval(ctx, s, link, operation, target, item); err != nil {
				return err
			}
			result = resultOf(func() *models.NodeOperation {
				found, _ := loadOperation(ctx, s, operation.ID)
				return found
			}())
		}
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			if target.NodeClusterID != nil {
				if _, err := models.Lock[models.NodeCluster](u.Ctx, *target.NodeClusterID); err != nil {
					return err
				}
			}
			res, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM node_workload_nodes WHERE node_id=$1 AND node_workload_id=$2 AND instance=1", target.ID, item.workload.ID)
			if err != nil {
				return err
			}
			if rows, _ := res.RowsAffected(); rows > 0 {
				routed, err := receivedClusterTraffic(u.Ctx, item.workload)
				if err != nil {
					return err
				}
				if routed && target.NodeClusterID != nil {
					cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *target.NodeClusterID)
					if err != nil {
						return err
					}
					if cluster != nil {
						if _, err := nodenetwork.Queue(u, cluster.ID); err != nil {
							return err
						}
					}
				}
				released = true
			}
			return nil
		}); err != nil {
			return err
		}
	}
	_ = released
	return nil
}

func queueTargetRemoval(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operation *models.NodeOperation, target *models.Node, item member) error {
	deployed, err := targetDeployed(ctx, s, operation, target, item.workload.ID)
	if err != nil || !deployed || item.revision == nil {
		return err
	}
	outcome := apiwrite.M("target_removal", "skipped: the target server is offline")
	if target.IsUsable && nodenetwork.Connected(target) {
		deadline := nowOf(s).Add(5 * time.Minute)
		removal, err := runLifecycle(ctx, s, link, target.ID, item.workload.ID, item.revision.ID, "remove", operation.RequestedByID, nil, deadline, operation.ID)
		switch {
		case err != nil:
			outcome.Set("target_removal", "failed: "+limit(err.Error(), 500))
		case removal != nil && removal.Status == clusternode.Succeeded:
			outcome.Set("target_removal", "removed")
			outcome.Set("target_removal_operation_uuid", removal.UUID)
		case removal != nil && removal.Error != nil:
			outcome.Set("target_removal", "failed: "+limit(*removal.Error, 500))
		default:
			outcome.Set("target_removal", "failed: the removal did not succeed")
		}
	}
	return checkpoint(ctx, s, operation.ID, outcome)
}

func restoreRunning(ctx context.Context, s *apiwrite.Service, operation *models.NodeOperation, group []member) error {
	ids := make([]int64, 0, len(group)+1)
	for _, item := range group {
		ids = append(ids, item.workload.ID)
	}
	if len(ids) == 0 && operation.NodeWorkloadID != nil {
		ids = append(ids, *operation.NodeWorkloadID)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, id := range ids {
			workloadRow, err := models.Lock[models.NodeWorkload](u.Ctx, id)
			if err != nil || workloadRow == nil {
				continue
			}
			if workloadRow.DesiredState == "removed" {
				if err := models.Update(u.Ctx, workloadRow, apiwrite.M("desired_state", "running")); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
