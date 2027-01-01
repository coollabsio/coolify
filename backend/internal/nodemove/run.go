package nodemove

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

func activeStatus(status string) bool {
	return status == clusternode.Queued || status == clusternode.Dispatched || status == clusternode.Running || status == clusternode.Verifying
}

func activeOperationStatus(status string) bool {
	return activeStatus(status) || status == clusternode.Uncertain
}

func loadOperation(ctx context.Context, s *apiwrite.Service, id int64) (*models.NodeOperation, error) {
	var operation *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", id)
		operation = found
		return err
	})
	return operation, err
}

func loadNode(ctx context.Context, s *apiwrite.Service, id int64) (*models.Node, error) {
	var node *models.Node
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.Node](u.Ctx, "", "id=$1", id)
		node = found
		return err
	})
	return node, err
}

// Run is MoveNodeWorkloadJob::handle(). It claims the operation and runs the move. A failed
// move is rolled back and ends the operation here; the returned error is only a failure of the
// worker itself.
func Run(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	ctx = s.Context(ctx)
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil {
		return err
	}
	if clusternode.Final(operation.Status) {
		return nil
	}
	claimed, err := claim(ctx, s, operationID, operation.Status, clusternode.Dispatched)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	if err := transition(ctx, s, operationID, clusternode.Running, nil); err != nil {
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		return err
	}
	if err := runMove(ctx, s, link, operationID); err != nil {
		_ = CleanUp(ctx, s, link, operationID)
		current, loadErr := loadOperation(ctx, s, operationID)
		if loadErr != nil {
			return loadErr
		}
		if current != nil && !clusternode.Final(current.Status) {
			summary, _ := RollbackSummary(ctx, s, current)
			columns := apiwrite.M("error", limit(err.Error()+summary, 2000))
			_ = transition(ctx, s, operationID, clusternode.Failed, columns)
		}
	}
	return nil
}

func runMove(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil {
		return err
	}
	source, err := loadNode(ctx, s, operation.NodeID)
	if err != nil {
		return err
	}
	if source == nil || source.NodeClusterID == nil {
		return errors.New("The source server no longer exists.")
	}
	request := requestOf(operation)
	var target *models.Node
	var group []member
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.FirstOwned[models.Node](u.Ctx, source.TeamID, "", "uuid=$2 AND node_cluster_id=$3",
			apiwrite.String(request.Get("target_node_uuid")), source.NodeClusterID)
		target = found
		return err
	})
	if err != nil {
		return err
	}
	if target == nil {
		return errors.New("the target server of the move no longer exists")
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		group, err = movingGroup(u.Ctx, operation, source)
		return err
	})
	if err != nil {
		return err
	}
	if len(group) != len(groupWorkloadIDs(operation))+1 {
		return errors.New("A service of the volume group was deleted after the move was queued. Start the move again.")
	}
	recovery := isRecovery(operation)
	if recovery {
		if err := ensureRecoverable(ctx, group, source); err != nil {
			return err
		}
	}
	var volumes []*models.NodeVolume
	if !recovery {
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			volumes, err = volumesToTransfer(u, group, source, target)
			return err
		})
		if err != nil {
			return err
		}
	}
	stateful := len(volumes) > 0
	timeout := normalTimeout
	if stateful {
		timeout = statefulTimeout
	}
	deadline := nowOf(s).Add(timeout - removalReserve)
	copyDeadline := nowOf(s).Add(timeout - statefulReserve)

	if stateful {
		volumeUUIDs := make([]any, len(volumes))
		for i, volume := range volumes {
			volumeUUIDs[i] = volume.UUID
		}
		if err := checkpoint(ctx, s, operationID, apiwrite.M("stateful", true, "volume_uuids", volumeUUIDs)); err != nil {
			return err
		}
	}

	// Give the target placement its address and name before it receives traffic.
	for _, item := range group {
		attached, err := targetHasPlacement(ctx, s, target.ID, item.workload.ID)
		if err != nil {
			return err
		}
		if attached {
			continue
		}
		id := item.workload.ID
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			op, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
			if err != nil || op == nil {
				return err
			}
			result := resultOf(op)
			items, _ := result.Get("target_attached_ids").([]any)
			exists := false
			for _, value := range items {
				if apiwrite.Int(value) == id {
					exists = true
					break
				}
			}
			if !exists {
				items = append(items, id)
			}
			result.Set("target_attached", true)
			result.Set("target_attached_ids", items)
			return models.Update(u.Ctx, op, apiwrite.M("result", result))
		}); err != nil {
			return err
		}
		if err := attachTarget(ctx, s, source, target, item.workload); err != nil {
			return err
		}
	}
	if err := queueNetwork(ctx, s, *source.NodeClusterID); err != nil {
		return err
	}
	routed, err := anyRouted(ctx, group)
	if err != nil {
		return err
	}
	if source.NodeClusterID != nil && routed {
		if err := waitNetworkRevision(ctx, s, link, *source.NodeClusterID, deadline); err != nil {
			return err
		}
	}
	if stateful {
		if err := copyVolumes(ctx, s, link, operationID, operation, source, target, volumes, copyDeadline); err != nil {
			return err
		}
	}

	deployments := map[int64]*models.NodeOperation{}
	for _, item := range deployOrder(ctx, group) {
		deployment, created, err := createDeploymentTarget(ctx, s, target, item.workload, item.revision, operation.RequestedByID)
		if err != nil {
			return err
		}
		if item.workload.ID == operationWorkloadID(operation) {
			if err := checkpoint(ctx, s, operationID, apiwrite.M("deployment_operation_uuid", deployment.UUID)); err != nil {
				return err
			}
		}
		if created {
			if err := workload.Run(ctx, s, link, deployment.ID); err != nil {
				return err
			}
		}
		finished, err := waitDeployment(ctx, s, deployment.ID, deadline, operationID)
		if err != nil {
			return err
		}
		deployments[item.workload.ID] = finished
		if finished == nil || finished.Status != clusternode.Succeeded {
			reason := ""
			if finished != nil && finished.Error != nil {
				reason = *finished.Error
			}
			name := "The workload"
			if len(group) > 1 {
				name = "The service " + text(item.workload.StackService)
			}
			return fmt.Errorf("%s did not become ready on the target server. The source remains active. %s", name, reason)
		}
	}
	mainDeployment := deployments[operationWorkloadID(operation)]
	if err := checkpoint(ctx, s, operationID, apiwrite.M("target_ready", true)); err != nil {
		return err
	}
	hasPorts := false
	for _, item := range group {
		if ports, err := exists[models.NodePublishedPort](ctx, s, "node_workload_id=$1", item.workload.ID); err != nil {
			return err
		} else if ports {
			hasPorts = true
		}
	}
	if source.NodeClusterID != nil && hasPorts {
		applyNetworkBestEffort(ctx, s, link, *source.NodeClusterID)
	}
	if routed {
		if err := phpSleep(ctx, ingressSettle); err != nil {
			return err
		}
	}

	var removalOperation *models.NodeOperation
	if !recovery {
		for _, item := range group {
			removal, err := runLifecycle(ctx, s, link, source.ID, item.workload.ID, item.revision.ID, "remove", operation.RequestedByID, nil, deadline, operationID)
			if err != nil {
				if !stateful {
					return errors.New("The source workload could not be removed after the target became ready.")
				}
				if cpErr := checkpoint(ctx, s, operationID, apiwrite.M("source_removal", "failed: "+limit(err.Error(), 500))); cpErr != nil {
					return cpErr
				}
				continue
			}
			if removalOperation == nil {
				removalOperation = removal
			}
			if removal == nil || removal.Status != clusternode.Succeeded {
				if !stateful {
					return errors.New("The source workload could not be removed after the target became ready.")
				}
				reason := ""
				if removal != nil && removal.Error != nil {
					reason = *removal.Error
				}
				if cpErr := checkpoint(ctx, s, operationID, apiwrite.M("source_removal", "failed: "+limit(reason, 500))); cpErr != nil {
					return cpErr
				}
			}
		}
	}
	// After a recovery the set of the offline source has the workload until this. Sentinel removes the old container when the server comes back
	// and gets its set.
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID)
		if err != nil {
			return err
		}
		if cluster == nil {
			return nil
		}
		for _, item := range group {
			if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM node_workload_nodes WHERE node_id=$1 AND node_workload_id=$2 AND instance=1",
				source.ID, item.workload.ID); err != nil {
				return err
			}
			workloadRow, err := models.First[models.NodeWorkload](u.Ctx, "id", "id=$1", item.workload.ID)
			if err != nil {
				return err
			}
			if workloadRow != nil && workloadRow.DesiredState == "removed" {
				if err := models.UpdateQuietly(u.Ctx, workloadRow, apiwrite.M("desired_state", "running")); err != nil {
					return err
				}
			}
		}
		if routed {
			if _, err := nodenetwork.Queue(u, cluster.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if stateful {
		if err := stopTransferService(ctx, s, link, operationID, source); err != nil {
			return err
		}
	}
	result := apiwrite.M()
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		op, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || op == nil {
			return err
		}
		result = resultOf(op)
		result.Set("target_node_uuid", target.UUID)
		if mainDeployment != nil {
			result.Set("deployment_operation_uuid", mainDeployment.UUID)
		}
		if removalOperation != nil {
			result.Set("removal_operation_uuid", removalOperation.UUID)
		} else {
			result.Set("removal_operation_uuid", nil)
		}
		if _, err := clusternode.Transition(u, operationID, clusternode.Verifying, apiwrite.M("result", result)); err != nil {
			return err
		}
		_, err = clusternode.Transition(u, operationID, clusternode.Succeeded, apiwrite.M("result", result))
		return err
	}); err != nil {
		return err
	}
	return nil
}

// NodeOperation has no accessor for its workload ID; this keeps the call sites readable.
func operationWorkloadID(operation *models.NodeOperation) int64 {
	if operation == nil || operation.NodeWorkloadID == nil {
		return 0
	}
	return *operation.NodeWorkloadID
}

func targetHasPlacement(ctx context.Context, s *apiwrite.Service, nodeID, workloadID int64) (bool, error) {
	found := false
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		found, err = placedOn(u.Ctx, workloadID, nodeID)
		return err
	})
	return found, err
}

func attachTarget(ctx context.Context, s *apiwrite.Service, source, target *models.Node, workloadRow *models.NodeWorkload) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if source.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID); err != nil {
				return err
			}
		}
		node, err := models.Lock[models.Node](u.Ctx, target.ID)
		if err != nil || node == nil {
			return err
		}
		if node.TeamID != workloadRow.TeamID {
			return errors.New("the target server and workload belong to different teams")
		}
		placed, err := placedOn(u.Ctx, workloadRow.ID, node.ID)
		if err != nil || placed {
			return err
		}
		if _, err := models.Lock[models.NodeWorkload](u.Ctx, workloadRow.ID); err != nil {
			return err
		}
		return workload.Place(u, *source.NodeClusterID, workloadRow.ID, node)
	})
}

func queueNetwork(ctx context.Context, s *apiwrite.Service, cluster int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
			return err
		}
		_, err := nodenetwork.Queue(u, cluster)
		return err
	})
}

func waitNetworkRevision(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster int64, deadline time.Time) error {
	if err := queueNetwork(ctx, s, cluster); err != nil {
		return err
	}
	var connected []int64
	var names []string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			names = append(names, node.Name)
			if nodenetwork.Connected(node) {
				connected = append(connected, node.ID)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(connected) == 0 {
		return refuse("The cluster network did not allow the target within %d seconds. Waiting for: %s. The source remains active.", int(networkWait.Seconds()), strings.Join(names, ", "))
	}
	waitCtx, cancel := context.WithTimeout(ctx, networkWait+10*time.Second)
	defer cancel()
	if deadline.Before(time.Now().Add(networkWait + 10*time.Second)) {
		cancel()
		waitCtx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	err = nodenetwork.Reconcile(waitCtx, s, link, cluster, connected...)
	if err == nil {
		return nil
	}
	var nodeErr *nodenetwork.NodeError
	if errors.As(err, &nodeErr) {
		return fmt.Errorf("Server %s could not apply the network for the target: %s The source remains active.", nodeErr.Name, limit(nodeErr.Err.Error(), 500))
	}
	pending := []string{}
	_ = s.InTx(ctx, func(u *apiwrite.Unit) error {
		clusterRow, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", cluster)
		if err != nil || clusterRow == nil {
			return err
		}
		nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			if nodenetwork.Connected(node) && !nodenetwork.HasApplied(node, clusterRow.DesiredRevision) {
				pending = append(pending, node.Name)
			}
		}
		return nil
	})
	if len(pending) == 0 {
		pending = names
	}
	return refuse("The cluster network did not allow the target within %d seconds. Waiting for: %s. The source remains active.",
		int(networkWait.Seconds()), strings.Join(pending, ", "))
}

func applyNetworkBestEffort(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster int64) {
	if err := queueNetwork(ctx, s, cluster); err != nil {
		logInfo("cannot queue network of cluster %d after a move: %v", cluster, err)
		return
	}
	var connected []int64
	_ = s.InTx(ctx, func(u *apiwrite.Unit) error {
		nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			if nodenetwork.Connected(node) {
				connected = append(connected, node.ID)
			}
		}
		return nil
	})
	if len(connected) == 0 {
		return
	}
	waitCtx, cancel := context.WithTimeout(ctx, networkWait+10*time.Second)
	defer cancel()
	if err := nodenetwork.Reconcile(waitCtx, s, link, cluster, connected...); err != nil {
		logInfo("cannot apply network of cluster %d after a move: %v", cluster, err)
	}
}

// createDeploymentTarget creates the deployment operation of a target placement, or returns the
// active one that another worker runs.
func createDeploymentTarget(ctx context.Context, s *apiwrite.Service, target *models.Node, workloadRow *models.NodeWorkload, revision *models.NodeWorkloadRevision, requester *int64) (operation *models.NodeOperation, created bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if target.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *target.NodeClusterID); err != nil {
				return err
			}
		}
		node, err := models.Lock[models.Node](u.Ctx, target.ID)
		if err != nil || node == nil {
			return orGone(err, "The target server no longer exists.")
		}
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadRow.ID)
		if err != nil || w == nil {
			return orGone(err, "The resource no longer exists.")
		}
		if node.TeamID != w.TeamID {
			return refuse("The resource is not placed on this server.")
		}
		placed, err := placedOn(u.Ctx, w.ID, node.ID)
		if err != nil {
			return err
		}
		if !placed {
			return refuse("The resource is not placed on this server.")
		}
		operations, err := models.List[models.NodeOperation](u.Ctx, "id DESC",
			"node_id=$1 AND node_workload_id=$2 AND command_type IN ('workload.deploy.v1','workload.lifecycle.v1') AND status IN ('queued','dispatched','running','verifying','uncertain')",
			node.ID, w.ID)
		if err != nil {
			return err
		}
		for _, active := range operations {
			if operationInstance(active) == 1 {
				if active.CommandType != "workload.deploy.v1" || active.NodeWorkloadRevisionID == nil || *active.NodeWorkloadRevisionID != revision.ID {
					return refuse("This resource already has an active operation on the target server. Wait until it finishes.")
				}
				operation, created = active, false
				return nil
			}
		}
		if err := models.Update(u.Ctx, w, apiwrite.M("desired_state", "running")); err != nil {
			return err
		}
		request := apiwrite.M("revision_uuid", revision.UUID, "configuration_hash", revision.ConfigurationHash,
			"pull_policy", "missing", "instance", int64(1), "part_of_move", true)
		key := fmt.Sprintf("deploy:%s:%s:%s", node.UUID, revision.UUID, phpvalue.UUID())
		found, isNew, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: node.ID, Workload: &w.ID, Revision: &revision.ID, Requester: requester,
			Command: "workload.deploy.v1", Key: key, Request: request,
		})
		if err != nil {
			return err
		}
		operation, created = found, isNew
		return nil
	})
	return operation, created, err
}

func operationInstance(operation *models.NodeOperation) int64 {
	value := apiwrite.Int(requestOf(operation).Get("instance"))
	if value < 1 {
		return 1
	}
	return value
}

func waitDeployment(ctx context.Context, s *apiwrite.Service, id int64, deadline time.Time, parentID int64) (*models.NodeOperation, error) {
	var last *models.NodeOperation
	for poll := 0; poll < int(deploymentWait.Seconds()); poll++ {
		operation, err := loadOperation(ctx, s, id)
		if err != nil {
			return nil, err
		}
		last = operation
		if last == nil || !activeStatus(last.Status) {
			return last, nil
		}
		if !nowOf(s).Before(deadline) {
			return last, nil
		}
		if parentID != 0 {
			_ = touchOperation(ctx, s, parentID)
		}
		if err := phpSleep(ctx, time.Second); err != nil {
			return last, err
		}
	}
	return last, nil
}

// createLifecycle creates the lifecycle operation of a move on a Node without changing the
// global desired state (updateDesiredState false, partOfMove true).
func createLifecycle(ctx context.Context, s *apiwrite.Service, nodeID, workloadID, revisionID int64, action string, requester *int64, stopTimeout *int) (*models.NodeOperation, error) {
	var operation *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, nodeID)
		if err != nil || node == nil {
			return orGone(err, "The server no longer exists.")
		}
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || w == nil {
			return orGone(err, "The resource no longer exists.")
		}
		if w.TeamID != node.TeamID {
			return refuse("The resource is not assigned to this server.")
		}
		placed, err := placedOn(u.Ctx, w.ID, node.ID)
		if err != nil {
			return err
		}
		if !placed {
			return refuse("The resource is not assigned to this server.")
		}
		revision, err := revisionByID(u.Ctx, w.ID, revisionID)
		if err != nil {
			return err
		}
		if revision == nil {
			return refuse("The revision to deploy no longer exists.")
		}
		if err := ensureCapability(node, "workload.lifecycle.v1"); err != nil {
			return err
		}
		if stopTimeout != nil {
			if *stopTimeout < 1 || *stopTimeout > 600 {
				return refuse("The stop timeout must be 1 to 600 seconds.")
			}
			if err := ensureReportedCapability(node, "workload.stop_timeout.v1"); err != nil {
				return err
			}
		}
		operations, err := models.List[models.NodeOperation](u.Ctx, "id DESC",
			"node_id=$1 AND node_workload_id=$2 AND command_type IN ('workload.deploy.v1','workload.lifecycle.v1') AND status IN ('queued','dispatched','running','verifying','uncertain')",
			node.ID, w.ID)
		if err != nil {
			return err
		}
		for _, active := range operations {
			if operationInstance(active) == 1 {
				return refuse("This workload already has an active operation.")
			}
		}
		if action == "start" || action == "restart" {
			if err := volumeElsewhere(u, w, node); err != nil {
				return err
			}
		}
		request := apiwrite.M("revision_uuid", revision.UUID, "action", action, "instance", int64(1), "part_of_move", true)
		if name := containerNameOn(u.Ctx, w, node); name != "" {
			request.Set("container_name", name)
		}
		if stopTimeout != nil {
			request.Set("stop_timeout_seconds", int64(*stopTimeout))
		}
		key := fmt.Sprintf("lifecycle:%s:%s:%s", node.UUID, w.UUID, phpvalue.UUID())
		operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: node.ID, Workload: &w.ID, Revision: &revision.ID, Requester: requester,
			Command: "workload.lifecycle.v1", Key: key, Request: request,
		})
		return err
	})
	return operation, err
}

func volumeElsewhere(u *apiwrite.Unit, w *models.NodeWorkload, node *models.Node) error {
	ids, err := models.Pluck[models.NodeVolume, int64](u.Ctx, "id", "id", "node_workload_id=$1", w.ID)
	if err != nil {
		return err
	}
	if w.NodeStackID != nil {
		shared, err := models.Pluck[models.NodeVolume, int64](u.Ctx, "id", "id",
			"id IN (SELECT node_volume_id FROM node_volume_mounts WHERE node_workload_id=$1)", w.ID)
		if err != nil {
			return err
		}
		ids = append(ids, shared...)
	}
	if len(ids) == 0 {
		return nil
	}
	volumes, err := models.List[models.NodeVolume](u.Ctx, "id", "id=ANY($1) AND node_id IS NOT NULL AND node_id<>$2", ids, node.ID)
	if err != nil || len(volumes) == 0 {
		return err
	}
	volume := volumes[0]
	server, err := models.First[models.Node](u.Ctx, "", "id=$1", *volume.NodeID)
	if err != nil {
		return err
	}
	name := "another server"
	if server != nil {
		name = server.Name
	}
	if volume.NodeStackID == nil {
		return refuse("The volume %s is on server %s. Move the application instead.", volume.Name, name)
	}
	others, _ := models.Pluck[models.NodeWorkload, string](u.Ctx, "stack_service", "id",
		"stack_service IS NOT NULL AND id<>$1 AND id IN (SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$2)", w.ID, volume.ID)
	joined := strings.Join(others, ", ")
	return refuse("The service %s shares the volume %s%s on server %s, so it runs only there. Move the service to move all of them.",
		text(w.StackService), volume.Name, func() string {
			if joined == "" {
				return ""
			}
			return " with " + joined
		}(), name)
}

func containerNameOn(ctx context.Context, w *models.NodeWorkload, node *models.Node) string {
	main, next := "coolify-"+w.UUID+"-main", "coolify-"+w.UUID+"-next"
	container, err := models.First[models.NodeContainer](ctx, "CASE WHEN state='running' THEN 0 ELSE 1 END, runtime_created_at DESC NULLS LAST, id DESC",
		"node_id=$1 AND node_workload_id=$2 AND name IN ($3,$4)", node.ID, w.ID, main, next)
	if err != nil || container == nil {
		return main
	}
	return container.Name
}

// runLifecycle creates and runs a lifecycle operation of a move, and waits until it ends.
func runLifecycle(ctx context.Context, s *apiwrite.Service, link nodelink.Link, nodeID, workloadID, revisionID int64, action string, requester *int64, stopTimeout *int, deadline time.Time, parentID int64) (*models.NodeOperation, error) {
	operation, err := createLifecycle(ctx, s, nodeID, workloadID, revisionID, action, requester, stopTimeout)
	if err != nil {
		return nil, err
	}
	if err := workload.Manage(ctx, s, link, operation.ID); err != nil {
		return nil, err
	}
	return waitLifecycle(ctx, s, operation.ID, deadline, parentID)
}

func waitLifecycle(ctx context.Context, s *apiwrite.Service, id int64, deadline time.Time, parentID int64) (*models.NodeOperation, error) {
	var last *models.NodeOperation
	for {
		operation, err := loadOperation(ctx, s, id)
		if err != nil {
			return nil, err
		}
		last = operation
		if last == nil || clusternode.Final(last.Status) {
			return last, nil
		}
		if !nowOf(s).Before(deadline) {
			return last, nil
		}
		if parentID != 0 {
			_ = touchOperation(ctx, s, parentID)
		}
		if err := phpSleep(ctx, time.Second); err != nil {
			return last, err
		}
	}
}

// copyVolumes is MoveNodeWorkloadJob::copyVolumes(): serve on the source, warm pass, stop the
// source, final pass, verify, switch the volumes to the target.
func copyVolumes(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64, operation *models.NodeOperation, source, target *models.Node, volumes []*models.NodeVolume, deadline time.Time) error {
	names := make([]string, len(volumes))
	volumeIDs := make([]int64, len(volumes))
	for i, volume := range volumes {
		names[i] = podmanName(volume)
		volumeIDs[i] = volume.ID
	}
	secret := transferSecret(operation)
	if err := checkpoint(ctx, s, operationID, apiwrite.M("transfer_served", true)); err != nil {
		return err
	}
	service, err := serveVolumes(ctx, link, source, operation.UUID, names, text(target.WireGuardIP), secret, nowOf(s).Add(statefulTimeout))
	if err != nil {
		return err
	}
	required := service.Used
	if err := checkpoint(ctx, s, operationID, apiwrite.M("transfer_bytes", required)); err != nil {
		return err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.First[models.Node](u.Ctx, "", "id=$1", target.ID)
		if err != nil {
			return err
		}
		if fresh == nil {
			return errors.New("the target server no longer exists")
		}
		return checkTargetDisk(u, operationID, fresh, required)
	})
	if err != nil {
		return err
	}
	// Record the partial target data before the first pass writes to it.
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		ids := make([]int64, len(volumeIDs))
		copy(ids, volumeIDs)
		slices.Sort(ids)
		for _, id := range ids {
			if _, err := models.Lock[models.NodeVolume](u.Ctx, id); err != nil {
				return err
			}
		}
		for _, volume := range volumes {
			if err := upsertCopy(u, volume.ID, target.ID, stateReceiving, nil, false); err != nil {
				return err
			}
		}
		return checkpointUnit(u, operationID, apiwrite.M("receive_started", true))
	})
	if err != nil {
		return err
	}
	warmStarted := nowOf(s)
	if err := runPass(ctx, s, link, operationID, operation.UUID, target, "warm", service, secret, names, deadline); err != nil {
		return err
	}
	warmSeconds := int(math.Ceil(nowOf(s).Sub(warmStarted).Seconds()))
	neededSeconds := int(math.Ceil(float64(warmSeconds)*finalAndVerifyFactor)) + 60
	if nowOf(s).Add(time.Duration(neededSeconds) * time.Second).After(deadline) {
		return fmt.Errorf("The warm copy of the volumes took %d seconds, so the final copy and the check would not finish before the timeout of the move. The source remains active.", warmSeconds)
	}

	// Downtime starts. A fresh inventory decides whether a container runs.
	if err := workload.RefreshContainers(ctx, s, link, source); err != nil {
		return err
	}
	var group []member
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		group, err = movingGroup(u.Ctx, operation, source)
		return err
	})
	if err != nil {
		return err
	}
	for _, item := range group {
		running, err := exists[models.NodeContainer](ctx, s,
			"node_id=$1 AND node_workload_id=$2 AND is_managed AND state NOT IN ('exited','stopped','created','configured','dead')",
			source.ID, item.workload.ID)
		if err != nil {
			return err
		}
		if !running {
			continue
		}
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			if err := checkpointUnit(u, operationID, apiwrite.M("source_stopped", true)); err != nil {
				return err
			}
			return appendResultID(u, operationID, "source_stopped_ids", item.workload.ID)
		}); err != nil {
			return err
		}
		timeout := sourceStopTimeout
		stop, err := runLifecycle(ctx, s, link, source.ID, item.workload.ID, item.revision.ID, "stop", operation.RequestedByID, &timeout, deadline, operationID)
		if err != nil {
			return err
		}
		if stop == nil || stop.Status != clusternode.Succeeded {
			reason := ""
			if stop != nil && stop.Error != nil {
				reason = *stop.Error
			}
			return fmt.Errorf("The source workload could not be stopped for the final copy. %s", reason)
		}
	}
	if err := runPass(ctx, s, link, operationID, operation.UUID, target, "final", service, secret, names, deadline); err != nil {
		return err
	}
	if err := runPass(ctx, s, link, operationID, operation.UUID, target, "verify", service, secret, names, deadline); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		ids := append([]int64(nil), volumeIDs...)
		slices.Sort(ids)
		locked := make([]*models.NodeVolume, 0, len(ids))
		for _, id := range ids {
			volume, err := models.Lock[models.NodeVolume](u.Ctx, id)
			if err != nil {
				return err
			}
			if volume != nil {
				locked = append(locked, volume)
			}
		}
		if len(locked) != len(volumes) {
			return errors.New("A volume changed during the move. The source starts again.")
		}
		for _, volume := range locked {
			if volume.NodeID == nil || *volume.NodeID != source.ID {
				return errors.New("A volume changed during the move. The source starts again.")
			}
		}
		for _, volume := range locked {
			if err := models.Update(u.Ctx, volume, apiwrite.M("node_id", target.ID)); err != nil {
				return err
			}
		}
		if _, err := models.DeleteWhere[models.NodeVolumeCopy](u.Ctx,
			"node_volume_id=ANY($1) AND podman_name IS NULL AND node_id=$2", ids, target.ID); err != nil {
			return err
		}
		after := u.Now().Add(retainSourceDays * 24 * time.Hour)
		for _, volume := range locked {
			if err := upsertCopy(u, volume.ID, source.ID, stateRetained, &after, false); err != nil {
				return err
			}
		}
		return checkpointUnit(u, operationID, apiwrite.M("switched", true))
	})
}

func upsertCopy(u *apiwrite.Unit, volumeID, nodeID int64, state string, deleteAfter *time.Time, keptFromFailed bool) error {
	existing, err := models.First[models.NodeVolumeCopy](u.Ctx, "id DESC",
		"node_volume_id=$1 AND node_id=$2 AND podman_name IS NULL", volumeID, nodeID)
	if err != nil {
		return err
	}
	var deleteValue any
	if deleteAfter != nil {
		deleteValue = *deleteAfter
	}
	if existing != nil {
		return models.Update(u.Ctx, existing, apiwrite.M("state", state, "delete_after", deleteValue))
	}
	_, err = models.Create[models.NodeVolumeCopy](u.Ctx, apiwrite.M("node_volume_id", volumeID, "node_id", nodeID,
		"state", state, "delete_after", deleteValue, "podman_name", nil, "kept_from_failed_move", keptFromFailed))
	return err
}

func checkTargetDisk(u *apiwrite.Unit, moveID int64, target *models.Node, required int64) error {
	metadata := clusternode.Metadata(target)
	raw := metadata.Get("disk_available_bytes")
	numeric := false
	if raw != nil {
		switch raw.(type) {
		case float64, int64, int, int32, uint64:
			numeric = true
		default:
			numeric = !apiwrite.Blank(raw)
		}
	}
	if !numeric {
		logInfo("volume move skipped the free disk check: the target server reported no free disk. operation=%d target=%s required_bytes=%d",
			moveID, target.UUID, required)
		return nil
	}
	available := int64(apiwrite.Float(raw))
	operations, err := models.List[models.NodeOperation](u.Ctx, "id",
		"command_type=$1 AND status IN ($2,$3,$4,$5,$6) AND id<>$7", Command,
		clusternode.Queued, clusternode.Dispatched, clusternode.Running, clusternode.Verifying, clusternode.Uncertain, moveID)
	if err != nil {
		return err
	}
	var reserved int64
	for _, other := range operations {
		if apiwrite.String(requestOf(other).Get("target_node_uuid")) != target.UUID {
			continue
		}
		reserved += apiwrite.Int(resultOf(other).Get("transfer_bytes"))
	}
	free := available - reserved
	if free < int64(math.Ceil(float64(required)*1.1)) {
		after := ""
		if reserved > 0 {
			after = " after other moves to it"
		}
		return fmt.Errorf("Server %s has %s of free disk%s, but the volumes use %s. The source remains active.",
			target.Name, phpvalue.FormatBytes(float64(max(int64(0), free))), after, phpvalue.FormatBytes(float64(required)))
	}
	return nil
}

func runPass(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64, transferID string, target *models.Node, pass string, service *volumeService, secret string, names []string, deadline time.Time) error {
	attempt := 1
	connectionErrors := 0
	var progressWrittenAt *time.Time
	for {
		if !nowOf(s).Before(deadline) {
			return fmt.Errorf("The %s copy of the volumes did not finish in time.", pass)
		}
		state, err := receiveVolumes(ctx, link, target, transferID, pass, service.Address, service.Port, secret, names)
		if err != nil {
			if connectionError(err) {
				connectionErrors++
				if connectionErrors >= 5 {
					return err
				}
				if sleepErr := phpSleep(ctx, transferPoll); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return err
		}
		connectionErrors = 0
		_ = touchOperation(ctx, s, operationID)
		now := nowOf(s)
		if state.State != "running" || progressWrittenAt == nil || !progressWrittenAt.Add(transferProgress).After(now) {
			if err := checkpointTransfer(ctx, s, operationID, pass, attempt, state); err != nil {
				return err
			}
			progressWrittenAt = &now
		}
		if state.State == "succeeded" {
			return nil
		}
		if state.State == "failed" {
			reason := state.Error
			if reason == "" {
				reason = "Sentinel reported no reason."
			}
			if pass == "verify" {
				return fmt.Errorf("The copy of the volumes does not match the source: %s", reason)
			}
			if attempt >= transferPassAttempts {
				return fmt.Errorf("The %s copy of the volumes failed: %s", pass, reason)
			}
			attempt++
		}
		if err := phpSleep(ctx, transferPoll); err != nil {
			return err
		}
	}
}

func checkpointTransfer(ctx context.Context, s *apiwrite.Service, operationID int64, pass string, attempt int, state receiveState) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil {
			return err
		}
		result := resultOf(operation)
		transfers, _ := result.Get("transfers").(*apiwrite.Map)
		if transfers == nil {
			transfers = apiwrite.M()
		}
		transfers.Set(pass, apiwrite.M("state", state.State, "bytes_done", state.BytesDone, "bytes_total", state.BytesTotal, "attempt", int64(attempt)))
		result.Set("transfers", transfers)
		return models.Update(u.Ctx, operation, apiwrite.M("result", result))
	})
}

func stopTransferService(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64, source *models.Node) error {
	operation, err := loadOperation(ctx, s, operationID)
	if err != nil || operation == nil {
		return err
	}
	result := resultOf(operation)
	if !apiwrite.Bool(result.Get("transfer_served")) || apiwrite.Bool(result.Get("transfer_stopped")) {
		return nil
	}
	if err := stopServe(ctx, link, source, operation.UUID); err != nil {
		return checkpoint(ctx, s, operationID, apiwrite.M("transfer_stop", "failed: "+limit(err.Error(), 500)))
	}
	return checkpoint(ctx, s, operationID, apiwrite.M("transfer_stopped", true))
}
