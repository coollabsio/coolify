package nodescale

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"github.com/google/uuid"
)

const (
	leavingTimeout  = 15 * time.Minute
	removeWait      = 4 * time.Minute
	removePollEvery = time.Second
	lifecycleWait   = 10 * time.Minute
)

var containerReplica = regexp.MustCompile(`\Acoolify-[^-]+-([1-9]\d*)-(?:main|next)\z`)

type removeState struct {
	workload  *models.NodeWorkload
	node      *models.Node
	entry     *models.NodeWorkloadSetEntry
	removeOp  *models.NodeOperation
	revision  *models.NodeWorkloadRevision
	online    bool
	othersRun bool
}

func leavingKey(workloadID, nodeID, instance int64) string {
	return fmt.Sprintf("node-workload-replica-leaving:%d:%d:%d", workloadID, nodeID, instance)
}

func replicaSetID(id string, instance int64) string {
	if instance > 1 {
		return fmt.Sprintf("%s-%d", id, instance)
	}
	return id
}

func replicaContainerName(setID, slot string) string { return "coolify-" + setID + "-" + slot }

func containerInstance(name string) int64 {
	if match := containerReplica.FindStringSubmatch(name); match != nil {
		if n, err := strconv.ParseInt(match[1], 10, 64); err == nil {
			return n
		}
	}
	return 1
}

// RemoveReplica removes one replica (Node, instance) of a workload after its number of replicas went
// down or its server left the selection (decision 0042). It waits while another replica deploys,
// and keeps the replica when no other one runs; another instance on the same server counts as
// another replica. Sentinel drains the endpoint while the other replicas serve, then removes the
// container. Then Coolify removes the placement, and only this one. An offline server gets no
// command: the desired set that it gets when it connects again no longer has the placement.
//
// wait is true when the job should run again later (live.Release). Call it without a transaction.
func RemoveReplica(ctx context.Context, s *apiwrite.Service, workloadID, nodeID int64, requestedBy *int64, instance int64) (wait bool, err error) {
	state, err := loadRemoveState(ctx, s, workloadID, nodeID, instance)
	if err != nil || state == nil {
		return false, err
	}
	cache, err := s.Cache()
	if err != nil {
		return false, err
	}
	key := leavingKey(workloadID, nodeID, instance)
	if state.online {
		deploying, err := anotherReplicaDeploys(ctx, s, workloadID, nodeID, instance)
		if err != nil {
			return false, err
		}
		if deploying {
			return true, nil
		}
		if !state.othersRun {
			return false, nil
		}
	}
	if err := cache.Put(ctx, key, "1", leavingTimeout); err != nil {
		return false, err
	}
	if !state.online || state.revision == nil {
		return false, finishRemoval(ctx, s, cache, key, workloadID, nodeID, instance, nil, 0)
	}
	supported, _ := clusternode.Supports(state.node, reconcileCapability)
	useSet := supported && (state.entry != nil || state.removeOp != nil)
	if !useSet {
		if err := removeWithLifecycle(ctx, s, state, requestedBy, instance); err != nil {
			return false, err
		}
		return false, finishRemoval(ctx, s, cache, key, workloadID, nodeID, instance, nil, 0)
	}

	// Desired state path: forget the entry, send the changed set, wait until Sentinel reports the
	// replica removed, then detach the placement.
	operation, err := prepareSetRemoval(ctx, s, state, requestedBy, instance)
	if err != nil {
		return false, err
	}
	if err := workload.SyncSet(ctx, s, clusternode.Link(), nodeID); err != nil {
		log.Printf("nodescale: cannot send the set of server %d after removing a replica: %v", nodeID, err)
	}
	removed := operation == nil
	if operation != nil && clusternode.Final(operation.Status) {
		removed = operation.Status == clusternode.Succeeded
	}
	if !removed && operation != nil {
		deadline := time.Now().Add(removeWait)
		for time.Now().Before(deadline) {
			current, err := operationState(ctx, s, operation.ID)
			if err != nil {
				return false, err
			}
			if current == nil || clusternode.Final(current.Status) || current.Status == clusternode.Uncertain {
				removed = current != nil && current.Status == clusternode.Succeeded
				break
			}
			if current.Status == clusternode.Dispatched {
				node, err := nodeState(ctx, s, nodeID)
				if err != nil {
					return false, err
				}
				if node == nil || !nodenetwork.Connected(node) {
					break
				}
			}
			if err := phpvalue.Sleep(ctx, removePollEvery); err != nil {
				return false, err
			}
		}
	}
	if removed {
		return false, finishRemoval(ctx, s, cache, key, workloadID, nodeID, instance, nil, 0)
	}
	return false, finishRemoval(ctx, s, cache, key, workloadID, nodeID, instance, state.entry, operationID(operation))
}

func operationID(operation *models.NodeOperation) int64 {
	if operation == nil {
		return 0
	}
	return operation.ID
}

func loadRemoveState(ctx context.Context, s *apiwrite.Service, workloadID, nodeID, instance int64) (state *removeState, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		work, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || work == nil {
			return err
		}
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		if err != nil || node == nil {
			return err
		}
		placements, err := Placements(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		selection, err := selectedNodeIDs(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		keep, remove := Plan(placements, max(1, work.Replicas), selection)
		found := false
		for _, place := range remove {
			if place.Node != nil && place.Node.ID == nodeID && place.Instance == instance {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		entry, err := models.First[models.NodeWorkloadSetEntry](u.Ctx, "", "node_id=$1 AND node_workload_id=$2 AND instance=$3", nodeID, workloadID, instance)
		if err != nil {
			return err
		}
		removeOp, err := latestRemoveOperation(u.Ctx, nodeID, workloadID, instance)
		if err != nil {
			return err
		}
		revision, err := deployedRevision(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		if revision == nil {
			if revision, err = latestRevision(u.Ctx, workloadID); err != nil {
				return err
			}
		}
		state = &removeState{workload: work, node: node, entry: entry, removeOp: removeOp, revision: revision, online: !Offline(node)}
		keepKeys := map[string]bool{}
		keepNodes := map[int64]bool{}
		for _, place := range keep {
			if place.Node != nil {
				keepKeys[fmt.Sprintf("%d:%d", place.Node.ID, place.Instance)] = true
				keepNodes[place.Node.ID] = true
			}
		}
		if state.online && len(keepNodes) > 0 {
			containers, err := models.List[models.NodeContainer](u.Ctx, "id", "node_workload_id=$1 AND is_managed AND state='running'", workloadID)
			if err != nil {
				return err
			}
			for _, container := range containers {
				if keepNodes[container.NodeID] && keepKeys[fmt.Sprintf("%d:%d", container.NodeID, containerInstance(container.Name))] {
					state.othersRun = true
					break
				}
			}
		}
		return nil
	})
	return state, err
}

func deployingOther(ctx context.Context, workloadID, nodeID, instance int64) (bool, error) {
	operations, err := models.List[models.NodeOperation](ctx, "id",
		"node_workload_id=$1 AND command_type='workload.deploy.v1' AND status IN ('queued','dispatched','running','verifying','uncertain')", workloadID)
	if err != nil {
		return false, err
	}
	for _, operation := range operations {
		value := int64(1)
		if request, ok := operation.Request.Decode().(*apiwrite.Map); ok && request != nil {
			value = max(1, apiwrite.Int(request.Get("instance")))
		}
		if operation.NodeID != nodeID || value != instance {
			return true, nil
		}
	}
	return false, nil
}

func anotherReplicaDeploys(ctx context.Context, s *apiwrite.Service, workloadID, nodeID, instance int64) (deploying bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		deploying, err = deployingOther(u.Ctx, workloadID, nodeID, instance)
		return err
	})
	return deploying, err
}

func prepareSetRemoval(ctx context.Context, s *apiwrite.Service, state *removeState, requestedBy *int64, instance int64) (operation *models.NodeOperation, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if state.node.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *state.node.NodeClusterID); err != nil {
				return err
			}
		}
		node, err := models.Lock[models.Node](u.Ctx, state.node.ID)
		if err != nil {
			return err
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, state.workload.ID)
		if err != nil {
			return err
		}
		if node == nil || work == nil {
			return nil
		}
		operation, err = latestRemoveOperation(u.Ctx, node.ID, work.ID, instance)
		if err != nil {
			return err
		}
		if operation == nil {
			slot := "main"
			if state.entry != nil && state.entry.ContainerSlot != "" {
				slot = state.entry.ContainerSlot
			}
			name := replicaContainerName(replicaSetID(work.UUID, instance), slot)
			request := apiwrite.M("revision_uuid", optionalText(state.revision.UUID), "action", "remove", "instance", instance, "container_name", name)
			operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
				Node: node.ID, Workload: &work.ID, Revision: &state.revision.ID, Requester: requestedBy, Command: lifecycleCommand,
				Key: fmt.Sprintf("lifecycle:%s:%s:%s", node.UUID, replicaSetID(work.UUID, instance), uuid.New().String()), Request: request,
			})
			if err != nil {
				return err
			}
		}
		if operation.Status == clusternode.Queued {
			if operation, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil); err != nil {
				return err
			}
		}
		_, err = models.DeleteWhere[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node.ID, work.ID, instance)
		return err
	})
	return operation, err
}

func optionalText(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func latestRemoveOperation(ctx context.Context, nodeID, workloadID, instance int64) (*models.NodeOperation, error) {
	operations, err := models.List[models.NodeOperation](ctx, "id DESC",
		"node_id=$1 AND node_workload_id=$2 AND command_type=$3", nodeID, workloadID, lifecycleCommand)
	if err != nil {
		return nil, err
	}
	for _, operation := range operations {
		request, ok := operation.Request.Decode().(*apiwrite.Map)
		if !ok || request == nil {
			continue
		}
		if apiwrite.String(request.Get("action")) != "remove" {
			continue
		}
		if max(1, apiwrite.Int(request.Get("instance"))) != instance {
			continue
		}
		return operation, nil
	}
	return nil, nil
}

func operationState(ctx context.Context, s *apiwrite.Service, id int64) (operation *models.NodeOperation, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", id)
		return err
	})
	return operation, err
}

func nodeState(ctx context.Context, s *apiwrite.Service, id int64) (node *models.Node, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err = models.First[models.Node](u.Ctx, "", "id=$1", id)
		return err
	})
	return node, err
}

func removeWithLifecycle(ctx context.Context, s *apiwrite.Service, state *removeState, requestedBy *int64, instance int64) error {
	var operation *models.NodeOperation
	var names []string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		if state.node.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *state.node.NodeClusterID); err != nil {
				return err
			}
		}
		node, err := models.Lock[models.Node](u.Ctx, state.node.ID)
		if err != nil {
			return err
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, state.workload.ID)
		if err != nil {
			return err
		}
		if node == nil || work == nil {
			return nil
		}
		operation, err = latestRemoveOperation(u.Ctx, node.ID, work.ID, instance)
		if err != nil {
			return err
		}
		slot := "main"
		if state.entry != nil && state.entry.ContainerSlot != "" {
			slot = state.entry.ContainerSlot
		}
		setID := replicaSetID(work.UUID, instance)
		containers, err := models.List[models.NodeContainer](u.Ctx, "id", "node_id=$1 AND node_workload_id=$2 AND is_managed", node.ID, work.ID)
		if err != nil {
			return err
		}
		for _, container := range containers {
			if container.Name == replicaContainerName(setID, "main") || container.Name == replicaContainerName(setID, "next") {
				names = append(names, container.Name)
			}
		}
		if len(names) == 0 {
			names = []string{replicaContainerName(setID, slot)}
		}
		if operation == nil {
			request := apiwrite.M("revision_uuid", optionalText(state.revision.UUID), "action", "remove", "instance", instance, "container_name", names[0])
			operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
				Node: node.ID, Workload: &work.ID, Revision: &state.revision.ID, Requester: requestedBy, Command: lifecycleCommand,
				Key: fmt.Sprintf("lifecycle:%s:%s:%s", node.UUID, setID, uuid.New().String()), Request: request,
			})
			if err != nil {
				return err
			}
		}
		if operation.Status == clusternode.Queued {
			if operation, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil); err != nil {
				return err
			}
		}
		_, err = models.DeleteWhere[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node.ID, work.ID, instance)
		return err
	})
	if err != nil || operation == nil {
		return err
	}
	if clusternode.Final(operation.Status) {
		return nil
	}
	var failure error
	for index, name := range names {
		commandID := operation.UUID
		if index > 0 {
			slot := "next"
			if name == replicaContainerName(replicaSetID(state.workload.UUID, instance), "main") {
				slot = "main"
			}
			commandID = operation.UUID + "-" + slot
		}
		sendCtx, cancel := context.WithTimeout(ctx, lifecycleWait)
		_, err := nodelink.Send(sendCtx, clusternode.Link(), state.node.UUID, &controlv1.Command{
			CommandId: commandID, CommandType: protocol.CapabilityWorkloadLifecycle,
			Payload: &controlv1.Command_WorkloadLifecycle{WorkloadLifecycle: &controlv1.WorkloadLifecycleRequest{
				Name: name, Action: controlv1.WorkloadLifecycleAction_WORKLOAD_LIFECYCLE_ACTION_REMOVE,
			}},
		})
		cancel()
		if err != nil {
			failure = err
			break
		}
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.Node](u.Ctx, state.node.ID); err != nil {
			return err
		}
		current, err := models.Lock[models.NodeOperation](u.Ctx, operation.ID)
		if err != nil || current == nil || clusternode.Final(current.Status) {
			return err
		}
		if failure != nil {
			_, err = clusternode.Transition(u, current.ID, clusternode.Failed, apiwrite.M("error", clusternode.Limit(failure.Error(), 2000)))
		} else {
			_, err = clusternode.Transition(u, current.ID, clusternode.Succeeded, nil)
		}
		return err
	})
}

func finishRemoval(ctx context.Context, s *apiwrite.Service, cache interface {
	Forget(context.Context, string) error
}, key string, workloadID, nodeID, instance int64, restoreEntry *models.NodeWorkloadSetEntry, operationID int64) error {
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		if err != nil {
			return err
		}
		if node != nil && node.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *node.NodeClusterID); err != nil {
				return err
			}
		}
		lockedNode, err := models.Lock[models.Node](u.Ctx, nodeID)
		if err != nil {
			return err
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil {
			return err
		}
		if restoreEntry != nil {
			exists, err := models.Exists[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", nodeID, workloadID, instance)
			if err != nil {
				return err
			}
			if !exists {
				if _, err := models.Create[models.NodeWorkloadSetEntry](u.Ctx, apiwrite.M(
					"node_id", restoreEntry.NodeID, "node_workload_id", restoreEntry.NodeWorkloadID, "instance", restoreEntry.Instance,
					"node_workload_revision_id", restoreEntry.NodeWorkloadRevisionID, "node_operation_id", plain(restoreEntry.NodeOperationID),
					"desired_state", restoreEntry.DesiredState, "container_slot", restoreEntry.ContainerSlot,
					"replaces_slot", plain(restoreEntry.ReplacesSlot), "network_revision", restoreEntry.NetworkRevision,
					"pull_policy", restoreEntry.PullPolicy, "redeploy", restoreEntry.Redeploy, "entry_hash", plain(restoreEntry.EntryHash),
				)); err != nil {
					return err
				}
			}
		}
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2 AND instance=$3`, workloadID, nodeID, instance)
		if err != nil {
			return err
		}
		if operationID > 0 && restoreEntry != nil {
			if op, err := models.Lock[models.NodeOperation](u.Ctx, operationID); err != nil {
				return err
			} else if op != nil && !clusternode.Final(op.Status) {
				if _, err := clusternode.Transition(u, op.ID, clusternode.Failed, apiwrite.M("error", "The server did not confirm the removal of the replica. Its desired set removes it.")); err != nil && !errors.Is(err, clusternode.ErrTransition) {
					return err
				}
			}
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return nil
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\SyncNodeWorkloadSetJob`, Args: handoff.Args{"nodeId": nodeID}})
		if lockedNode != nil && work != nil {
			traffic, err := ReceivesClusterTraffic(u, work)
			if err != nil {
				return err
			}
			if traffic && lockedNode.NodeClusterID != nil {
				if _, err := nodenetwork.Queue(u, *lockedNode.NodeClusterID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := cache.Forget(ctx, key); err != nil {
		log.Printf("nodescale: cannot clear the leaving mark of workload %d on server %d: %v", workloadID, nodeID, err)
	}
	return nil
}
