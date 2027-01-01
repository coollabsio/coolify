package nodemove

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/models"
)

func runsWorkloads(node *models.Node) bool {
	return node != nil && (node.Role == "worker" || node.Role == "controller-worker")
}

func selectedNodes(ctx context.Context, workloadID int64) ([]int64, error) {
	rows, err := models.Select[int64](ctx, "SELECT node_id FROM node_workload_selected_nodes WHERE node_workload_id=$1", workloadID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row != nil {
			ids = append(ids, *row)
		}
	}
	return ids, nil
}

func runsOnNode(ctx context.Context, workloadID, nodeID int64) (bool, error) {
	return models.Exists[models.NodeWorkload](ctx, "id=$1 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$2)", workloadID, nodeID)
}

// selectTarget chooses a server for a move whose request named none, with the placement rules:
// a workload server of the cluster that runs no placement of the workload, is in its selection
// when it has one, and has the most free memory.
func selectTarget(ctx context.Context, cluster *models.NodeCluster, workload *models.NodeWorkload) (*models.Node, error) {
	nodes, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1 AND team_id=$2 AND is_usable", cluster.ID, workload.TeamID)
	if err != nil {
		return nil, err
	}
	selected, err := selectedNodes(ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	type scored struct {
		node *models.Node
		free float64
	}
	candidates := []scored{}
	for _, node := range nodes {
		if !runsWorkloads(node) || !nodenetwork.Connected(node) {
			continue
		}
		if len(selected) > 0 && !slices.Contains(selected, node.ID) {
			continue
		}
		placed, err := runsOnNode(ctx, workload.ID, node.ID)
		if err != nil {
			return nil, err
		}
		if placed {
			continue
		}
		free := 0.0
		metadata := clusternode.Metadata(node)
		if value, ok := metadata.Get("memory_available_bytes").(float64); ok {
			free = value
		} else if value := apiwrite.Float(metadata.Get("memory_available_bytes")); value > 0 {
			free = value
		}
		candidates = append(candidates, scored{node, free})
	}
	if len(candidates) == 0 {
		return nil, refuse("The cluster has no other workload server that can take this %s.", kindLabel(workload))
	}
	slices.SortStableFunc(candidates, func(a, b scored) int {
		if a.free != b.free {
			if a.free > b.free {
				return -1
			}
			return 1
		}
		return int(a.node.ID - b.node.ID)
	})
	return candidates[0].node, nil
}

// Create is the entry of MoveNodeWorkload and CreateMoveOperation: it validates the move,
// stores the coordinated workload.move.v1 operation, and dispatches MoveNodeWorkloadJob.
func Create(ctx context.Context, s *apiwrite.Service, in Request) (*Result, error) {
	ctx = s.Context(ctx)
	var result *Result
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		// Read the source and target before locking, to find the cluster first (lock order: cluster, Node, stack, workload, operation).
		var sourceID, targetID *int64
		if in.FailoverSourceID != nil {
			sourceID = in.FailoverSourceID
		} else if in.SourceID != nil {
			sourceID = in.SourceID
		} else {
			ids, err := models.Select[int64](u.Ctx, `SELECT n.id FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
WHERE p.node_workload_id=$1 ORDER BY n.id LIMIT 1`, in.WorkloadID)
			if err != nil {
				return err
			}
			if len(ids) == 0 || ids[0] == nil {
				return refuse("The resource is not placed on a server.")
			}
			value := *ids[0]
			sourceID = &value
		}
		source, err := models.First[models.Node](u.Ctx, "", "id=$1", *sourceID)
		if err != nil {
			return err
		}
		if source == nil {
			return refuse("The source server no longer exists.")
		}
		if source.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID); err != nil {
				return err
			}
		}
		if source, err = models.Lock[models.Node](u.Ctx, *sourceID); err != nil || source == nil {
			return orGone(err, "The source server no longer exists.")
		}
		// Read the workload before the locks to choose a target, then lock the target Node before
		// the workload, in the lock order of the code base.
		unlocked, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", in.WorkloadID)
		if err != nil || unlocked == nil {
			return orGone(err, "The resource no longer exists.")
		}
		if unlocked.TeamID != source.TeamID {
			return refuse("The resource and the server must belong to the same team.")
		}
		placed, err := placedOn(u.Ctx, unlocked.ID, source.ID)
		if err != nil {
			return err
		}
		if !placed {
			return refuse("This %s is not placed on server %s.", kindLabel(unlocked), source.Name)
		}
		// The target was known when the request named one. Without it, choose one now.
		if in.TargetID != nil {
			targetID = in.TargetID
		} else {
			if source.NodeClusterID == nil {
				return refuse("Select another server in the same mesh.")
			}
			cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *source.NodeClusterID)
			if err != nil {
				return err
			}
			if cluster == nil {
				return refuse("Select another server in the same mesh.")
			}
			chosen, err := selectTarget(u.Ctx, cluster, unlocked)
			if err != nil {
				return err
			}
			targetID = &chosen.ID
		}
		target, err := models.First[models.Node](u.Ctx, "", "id=$1", *targetID)
		if err != nil {
			return err
		}
		if target == nil {
			return refuse("The target server no longer exists.")
		}
		if target, err = models.Lock[models.Node](u.Ctx, *targetID); err != nil || target == nil {
			return orGone(err, "The target server no longer exists.")
		}
		workloadRow, err := models.Lock[models.NodeWorkload](u.Ctx, in.WorkloadID)
		if err != nil || workloadRow == nil {
			return orGone(err, "The resource no longer exists.")
		}
		if workloadRow.TeamID != source.TeamID {
			return refuse("The resource and the server must belong to the same team.")
		}
		if placed, err = placedOn(u.Ctx, workloadRow.ID, source.ID); err != nil {
			return err
		} else if !placed {
			return refuse("This %s is not placed on server %s.", kindLabel(workloadRow), source.Name)
		}

		recovery := in.FailoverSourceID != nil || IsOffline(source)
		if in.FailoverSourceID != nil && !IsOffline(source) {
			return refuse("Server %s is online again. Move the %s normally, so that Coolify copies its current data.", source.Name, kindLabel(workloadRow))
		}
		if source.ID == target.ID || source.TeamID != target.TeamID || source.NodeClusterID == nil || target.NodeClusterID == nil ||
			*source.NodeClusterID != *target.NodeClusterID || !runsWorkloads(target) {
			return refuse("Select another server in the same mesh.")
		}
		if err := ensureCapability(source, "workload.lifecycle.v1"); err != nil {
			return err
		}
		if err := ensureCapability(target, "workload.deploy.v1"); err != nil {
			return err
		}
		if err := ensureOneInstance(u.Ctx, workloadRow, source); err != nil {
			return err
		}
		if selected, err := selectedNodes(u.Ctx, workloadRow.ID); err != nil {
			return err
		} else if len(selected) > 0 && !slices.Contains(selected, target.ID) {
			return refuse("Server %s is not one of the selected servers of the replicas. Select it on the Servers page first.", target.Name)
		}
		if exists, err := runsOnNode(u.Ctx, workloadRow.ID, target.ID); err != nil {
			return err
		} else if exists {
			return refuse("Server %s already runs this %s.", target.Name, kindLabel(workloadRow))
		}

		revision, err := latestRevision(u.Ctx, workloadRow.ID)
		if err != nil || revision == nil {
			return orGone(err, "The resource has no image to deploy.")
		}
		members, err := groupMembers(u, workloadRow, source, revision)
		if err != nil {
			return err
		}
		for _, item := range members {
			if err := checkMoveRevision(u, source, target, item, recovery, in.RequesterID, len(members)); err != nil {
				return err
			}
		}
		ids := make([]int64, len(members))
		for i, item := range members {
			ids[i] = item.workload.ID
		}
		if moving, err := activeMoves(u.Ctx, ids); err != nil {
			return err
		} else if len(moving) > 0 {
			if len(members) > 1 {
				return refuse("A service of this volume group already has an active move.")
			}
			return refuse("This workload already has an active move.")
		}

		if recovery {
			if err := ensureRecoverable(u.Ctx, members, source); err != nil {
				return err
			}
		} else {
			volumes, err := volumesToTransfer(u, members, source, target)
			if err != nil {
				return err
			}
			if len(volumes) > 0 && !in.KeepVolumes {
				return refuse("A move of this %s must copy its volume data. Keep the volume data to move it.", kindLabel(workloadRow))
			}
			if len(volumes) > 0 {
				volumeIDs := make([]int64, len(volumes))
				for i, volume := range volumes {
					volumeIDs[i] = volume.ID
				}
				busy, err := idsWithRunningBackup(u.Ctx, volumeIDs, u.Now())
				if err != nil {
					return err
				}
				if len(busy) > 0 {
					return refuse("A backup of a volume of this %s runs now. Move it after the backup finishes.", kindLabel(workloadRow))
				}
			}
		}

		request := apiwrite.M("revision_uuid", revision.UUID, "target_node_uuid", target.UUID)
		if recovery {
			request.Set("recovery", true)
		}
		group := []any{}
		for _, item := range members[1:] {
			group = append(group, apiwrite.M("workload_id", item.workload.ID, "workload_uuid", item.workload.UUID, "revision_id", item.revision.ID))
		}
		if len(group) > 0 {
			request.Set("group", group)
		}
		key := fmt.Sprintf("move:%s:%s:%s:%s", source.UUID, target.UUID, workloadRow.UUID, phpvalue.UUID())
		operation, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: source.ID, Workload: &workloadRow.ID, Revision: &revision.ID, Requester: in.RequesterID,
			Command: Command, Key: key, Request: request,
		})
		if err != nil {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\MoveNodeWorkloadJob`, Args: handoff.Args{"operationId": operation.ID}})

		names := []string{}
		for _, item := range members[1:] {
			if item.workload.StackService != nil && *item.workload.StackService != "" {
				names = append(names, *item.workload.StackService)
			}
		}
		result = &Result{Operation: operation, Source: source, Target: target, Recovery: recovery, Group: names}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func orGone(err error, message string) error {
	if err != nil {
		return err
	}
	return refuse("%s", message)
}

func ensureOneInstance(ctx context.Context, workloadRow *models.NodeWorkload, source *models.Node) error {
	count, err := instanceCount(ctx, workloadRow.ID, source.ID)
	if err != nil {
		return err
	}
	if count > 1 {
		return refuse("Server %s runs more than one replica of this %s, so it cannot move. Change the replicas or the selection instead.",
			source.Name, kindLabel(workloadRow))
	}
	return nil
}

// MovingGroup is the workloads of a move with their revisions, for cleanup and failover. The
// source is the server of the operation.
func MovingGroupFor(ctx context.Context, operation *models.NodeOperation, source *models.Node) ([]*models.NodeWorkload, error) {
	group, err := movingGroup(ctx, operation, source)
	if err != nil {
		return nil, err
	}
	out := make([]*models.NodeWorkload, len(group))
	for i, item := range group {
		out[i] = item.workload
	}
	return out, nil
}

// GroupNames gives the stack services that move with the first workload of a group.
func GroupNames(members []*models.NodeWorkload) []string {
	names := []string{}
	for _, item := range members[1:] {
		if item.StackService != nil && *item.StackService != "" {
			names = append(names, *item.StackService)
		}
	}
	return names
}

// EffectiveTarget tells the name of the target of a move request without writing, for a refusal
// that names the servers in the dialog.
func EffectiveTarget(ctx context.Context, cluster *models.NodeCluster, workloadRow *models.NodeWorkload) (string, error) {
	node, err := selectTarget(ctx, cluster, workloadRow)
	if err != nil {
		return "", err
	}
	return node.Name, nil
}

// joinNames is used in a refusal.
func joinNames(names []string) string { return strings.Join(names, ", ") }
