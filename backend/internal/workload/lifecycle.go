package workload

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/backupstorage"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/models"
	"github.com/google/uuid"
)

const (
	actionStart  = "start"
	actionStop   = "stop"
	actionRemove = "remove"

	removeWait = 4 * time.Minute // Sentinel drains and stops a container before it removes it.
)

// Changed is the answer to an action on each server of an application.
type Changed struct {
	Operations []*models.NodeOperation
	Failures   []string // `<server>: <reason>`
}

// Stop stops the containers of the application and keeps them. The caller of this function, and of the next three, loads the
// workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy.
func Stop(ctx context.Context, s *apiwrite.Service, workload int64, requester *int64) (*Changed, error) {
	return change(ctx, s, workload, actionStop, requester)
}

// Start starts the stopped containers again.
func Start(ctx context.Context, s *apiwrite.Service, workload int64, requester *int64) (*Changed, error) {
	return change(ctx, s, workload, actionStart, requester)
}

// RemoveContainer removes the containers. The application stays and can be deployed again.
func RemoveContainer(ctx context.Context, s *apiwrite.Service, workload int64, requester *int64) (*Changed, error) {
	return change(ctx, s, workload, actionRemove, requester)
}

// Restart deploys the revision that runs again, with the image that the server has. Sentinel starts no container again that already
// has its desired state, and a new container replaces the old one without an interruption.
func Restart(ctx context.Context, s *apiwrite.Service, workload int64, requester *int64) (*Changed, error) {
	changed := &Changed{}
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		placed, err := targets(u.Ctx, workload, nil)
		if err != nil {
			return err
		}
		if active, err := activeIn(u.Ctx, workload, placed); err != nil || active != nil {
			return orRefuse(err, busyText)
		}
		entry, err := models.First[models.NodeWorkloadSetEntry](u.Ctx, "node_id, instance", "node_workload_id=$1", workload)
		if err != nil {
			return err
		}
		if entry == nil {
			return errNotDeployed
		}
		deployment, err := queueDeployment(u, s.Crypt, request{workload: workload, revision: &entry.NodeWorkloadRevisionID, requester: requester, pull: "missing"})
		if err == nil {
			changed.Operations = append(changed.Operations, deployment.Operation)
		}
		return err
	})
	return changed, err
}

const busyText = "This resource already has an active operation."

var errNotDeployed = refuse("The resource is not deployed. Deploy it first.")

func change(ctx context.Context, s *apiwrite.Service, workload int64, action string, requester *int64) (*Changed, error) {
	placed, err := placedOn(ctx, s, workload)
	if err != nil {
		return nil, err
	}
	changed := &Changed{}
	for _, p := range placed {
		operation, err := queueChange(ctx, s, p.placement, action, requester, true, false)
		if refusal, ok := refused(err); ok {
			changed.Failures = append(changed.Failures, p.name+": "+refusal.Message)
			continue
		}
		if err != nil {
			return nil, err
		}
		changed.Operations = append(changed.Operations, operation)
	}
	return changed, nil
}

// namedPlacement has the name of its server for a message.
type namedPlacement struct {
	*placement
	name string
}

func placedOn(ctx context.Context, s *apiwrite.Service, workload int64) (list []namedPlacement, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		placed, err := placements(u.Ctx, "node_workload_id=$1", workload)
		if err != nil {
			return err
		}
		if len(placed) == 0 {
			return refuse("The resource is not placed on a server.")
		}
		ids := make([]int64, len(placed))
		for i, p := range placed {
			ids[i] = p.Node
		}
		nodes, err := models.Related[models.Node](u.Ctx, ids)
		if err != nil {
			return err
		}
		for _, p := range placed {
			list = append(list, namedPlacement{p, placementName(nodes[p.Node].Name, p.Instance)})
		}
		return nil
	})
	return list, err
}

func setEntry(ctx context.Context, p *placement) (*models.NodeWorkloadSetEntry, error) {
	return models.Load[models.NodeWorkloadSetEntry](ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", p.Node, p.Workload, p.Instance)
}

// idle refuses a placement that a deployment or another action changes now.
func idle(ctx context.Context, p *placement) error {
	active, err := activeOperation(ctx, p.Node, p.Workload, p.Instance)
	if err == nil && active != nil {
		err = refuse(busyText)
	}
	return err
}

// queueChange stores the operation and starts its job. Without dispatch the caller runs Manage itself.
func queueChange(ctx context.Context, s *apiwrite.Service, p *placement, action string, requester *int64, dispatch, onlyReplica bool) (operation *models.NodeOperation, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, p.Node)
		if err != nil {
			return err
		}
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, p.Workload)
		if err != nil {
			return err
		}
		if node == nil || workload == nil || workload.TeamID != node.TeamID {
			return refuse("The resource is not placed on this server.")
		}
		if err := idle(u.Ctx, p); err != nil {
			return err
		}
		entry, err := setEntry(u.Ctx, p)
		if err != nil {
			return err
		}
		if supported, known := clusternode.Supports(node, reconcileCapability); known && !supported {
			return refuse("Upgrade Sentinel on this server.")
		}
		request := apiwrite.M("action", action, "instance", p.Instance)
		if onlyReplica {
			request.Set("only_replica", true)
		}
		var revision *int64
		if entry != nil {
			revision = &entry.NodeWorkloadRevisionID
			request.Set("container_name", containerName(setID(workload.UUID, p.Instance), entry.ContainerSlot))
		}
		if action != actionRemove {
			if entry == nil {
				return errNotDeployed
			}
			// The set has the same parts as a deployment.
			if err := unsupported(u.Ctx, s.Crypt, workload); err != nil {
				return err
			}
			if err := models.Update(u.Ctx, workload, apiwrite.M("desired_state", desiredAfter[action])); err != nil {
				return err
			}
		}
		operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: node.ID, Workload: &workload.ID, Revision: revision, Requester: requester, Command: lifecycleCommand,
			Key: fmt.Sprintf("lifecycle:%s:%s:%s", node.UUID, setID(workload.UUID, p.Instance), uuid.New()), Request: request,
		})
		if err == nil && dispatch {
			u.Dispatch(handoff.Job{Class: `App\Jobs\ManageNodeWorkloadJob`, Args: handoff.Args{"operationId": operation.ID}})
		}
		return err
	})
	return operation, err
}

var desiredAfter = map[string]string{actionStart: running, actionStop: stopped, actionRemove: removed}

func operationAction(operation *models.NodeOperation) string {
	return apiwrite.String(object(&operation.Request).Get("action"))
}

// Manage is ManageNodeWorkloadJob. It changes the desired set of the Node and sends it. The statuses of Sentinel end the operation, as
// for a deployment.
func Manage(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) error {
	var operation *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1 AND command_type=$2 AND status='queued'", id, lifecycleCommand)
		return err
	})
	if err != nil || operation == nil {
		return err
	}
	result, err := changeSet(ctx, s, link, operation.NodeID, func(u *apiwrite.Unit, _ *models.NodeCluster, node *models.Node) (setChange, error) {
		return prepareChange(u, node, id)
	})
	return sent(ctx, s, link, operation.NodeID, id, result, err)
}

func prepareChange(u *apiwrite.Unit, node *models.Node, id int64) (setChange, error) {
	found, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", id)
	if err != nil {
		return setChange{}, err
	}
	if found == nil || found.NodeWorkloadID == nil {
		return setChange{}, errNothingToDo
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, *found.NodeWorkloadID)
	if err != nil {
		return setChange{}, err
	}
	operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
	if err != nil {
		return setChange{}, err
	}
	if workload == nil || operation == nil || operation.Status != clusternode.Queued {
		return setChange{}, errNothingToDo
	}
	action := operationAction(operation)
	p := &placement{Workload: workload.ID, Node: node.ID, Instance: operationInstance(operation)}
	entry, err := setEntry(u.Ctx, p)
	if err != nil {
		return setChange{}, err
	}
	name := setID(workload.UUID, p.Instance)
	result := object(operation.Result)
	result.Set("previous_set_entry", storedEntry(entry))
	result.Set("command_id", operation.UUID)
	result.Set("converged_by", "sentinel")

	var change setChange
	if action == actionRemove {
		// The state stays "removed" when Sentinel does not answer, so a server that connects later removes the containers too.
		change.removes = []string{name}
		if entry != nil {
			if err := models.Delete(u.Ctx, entry); err != nil {
				return change, err
			}
		}
		if !apiwrite.Bool(object(&operation.Request).Get("only_replica")) {
			err = models.Update(u.Ctx, workload, apiwrite.M("desired_state", removed))
		}
	} else {
		if entry == nil {
			return change, errNotDeployed
		}
		change.puts = []string{name}
		err = models.Update(u.Ctx, entry, apiwrite.M("desired_state", desiredAfter[action], "node_operation_id", operation.ID, "redeploy", false))
	}
	if err != nil {
		return change, err
	}
	_, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, apiwrite.M("result", result))
	return change, err
}

// ChangeStopped is the end of ManageNodeWorkloadJob after its last try.
func ChangeStopped(ctx context.Context, s *apiwrite.Service, id int64) error {
	if err := JobStopped(ctx, s, id); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
		if err != nil || operation == nil || operation.Status != clusternode.Dispatched {
			return err
		}
		_, err = clusternode.Transition(u, id, clusternode.Uncertain, apiwrite.M("error", "The worker stopped before Sentinel answered."))
		return err
	})
}

// HasActiveOperation tells whether a deployment or an action of the application or of one of its previews is not finished.
func HasActiveOperation(ctx context.Context, s *apiwrite.Service, workload int64) (active bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		active, err = models.Exists[models.NodeOperation](u.Ctx,
			"node_workload_id IN (SELECT id FROM node_workloads WHERE id=$1 OR preview_of_id=$1) AND command_type IN ($2,$3,'workload.move.v1') AND status IN ('queued','dispatched','running','verifying','uncertain')",
			workload, deployCommand, lifecycleCommand)
		return err
	})
	return active, err
}

// QueueDelete starts DeleteNodeWorkloadJob. The caller checks the level Delete.
func QueueDelete(u *apiwrite.Unit, workload *models.NodeWorkload, requester int64, coolifyOnly, volumes bool) error {
	u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodeWorkloadJob`, Args: handoff.Args{
		"workloadId": workload.ID, "requestedById": requester, "deleteFromCoolifyOnly": coolifyOnly, "deleteVolumes": volumes,
	}})
	return nil
}

// Delete is DeleteNodeWorkloadJob. It removes the containers, and deletes the application only when each server did that. With
// coolifyOnly it does not wait for the servers. An application that no longer exists is no error. The caller deletes the previews first.
func Delete(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64, requester *int64, coolifyOnly, volumes bool) error {
	var workload *models.NodeWorkload
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		workload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", id)
		return err
	})
	if err != nil || workload == nil {
		return err
	}
	if !coolifyOnly {
		placed, err := placedOn(ctx, s, id)
		if _, nowhere := refused(err); err != nil && !nowhere {
			return err
		}
		var failures []string
		for _, p := range placed {
			err := removeFrom(ctx, s, link, p.placement, requester, false)
			if refusal, ok := refused(err); ok {
				failures = append(failures, p.name+": "+refusal.Message)
			} else if err != nil {
				return err
			}
		}
		if len(failures) > 0 {
			return refuse("%s", strings.Join(failures, " "))
		}
		if volumes {
			if err := deleteVolumes(ctx, s, link, ofWorkload, id, workload.TeamID, "The volumes of the deleted application '"+workload.Name+"'"); err != nil {
				return err
			}
		}
	}
	if err := deleteBackupSchedules(ctx, s, ofWorkload, id, volumes && !coolifyOnly); err != nil {
		return err
	}
	return deleteRecords(ctx, s, id)
}

// RemoveReplica removes the containers of one replica and waits for the end. The workload and its other replicas stay. The caller
// removes the placement after it.
func RemoveReplica(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workload, node, instance int64, requester *int64) error {
	return removeFrom(ctx, s, link, &placement{Workload: workload, Node: node, Instance: instance}, requester, true)
}

// removeFrom removes the containers of a placement and waits for the end. A *Refusal has the reason why they can still exist. With
// onlyReplica the workload keeps its desired state.
func removeFrom(ctx context.Context, s *apiwrite.Service, link nodelink.Link, p *placement, requester *int64, onlyReplica bool) error {
	exists := false
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		entry, err := setEntry(u.Ctx, p)
		if exists = entry != nil; err != nil || exists {
			return err
		}
		exists, err = models.Exists[models.NodeContainer](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND is_managed", p.Node, p.Workload)
		return err
	})
	if err != nil || !exists { // It was never deployed, or its containers are gone.
		return err
	}
	operation, err := queueChange(ctx, s, p, actionRemove, requester, false, onlyReplica)
	if err != nil {
		return err
	}
	if err := Manage(ctx, s, link, operation.ID); err != nil {
		return err
	}
	for deadline := time.Now().Add(removeWait); ; {
		err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
			operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", operation.ID)
			return err
		})
		switch {
		case err != nil:
			return err
		case operation == nil || operation.Status == clusternode.Succeeded:
			return nil
		case text(operation.Error) != "":
			return refuse("%s", *operation.Error)
		case clusternode.Final(operation.Status) || time.Now().After(deadline):
			return refuse("The container could not be removed.")
		}
		if err := phpvalue.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

// DeleteStopped is the end of DeleteNodeWorkloadJob after an error. It tells the team that the application still exists.
func DeleteStopped(ctx context.Context, s *apiwrite.Service, id int64, cause error) error {
	var operations []int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
		if err != nil || workload == nil {
			return err
		}
		if workload.DeletionRequestedAt != nil {
			if err := models.Update(u.Ctx, workload, apiwrite.M("deletion_requested_at", nil)); err != nil {
				return err
			}
		}
		if operations, err = models.Pluck[models.NodeOperation, int64](u.Ctx, "id", "id", "node_workload_id=$1 AND command_type=$2 AND status IN ('queued','dispatched')", id, lifecycleCommand); err != nil {
			return err
		}
		reason := "The worker stopped before the end."
		if refusal, ok := refused(cause); ok {
			reason = refusal.Message
		} else if cause != nil {
			log.Printf("workload: cannot delete application %s: %v", workload.UUID, cause)
		}
		u.Dispatch(handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", workload.TeamID), "success": false,
			"message": fmt.Sprintf("Application '%s' could not be deleted. Its container may still exist. You can delete it again, or select 'Remove from Coolify only' in the deletion dialog. Error: %s", workload.Name, reason),
		}})
		return nil
	})
	if err != nil {
		return err
	}
	for _, operation := range operations {
		if err := ChangeStopped(ctx, s, operation); err != nil {
			return err
		}
	}
	return nil
}

// deleteRecords deletes the application. The foreign keys delete or clear the rest.
func deleteRecords(ctx context.Context, s *apiwrite.Service, id int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		// The clusters whose Nodes know the application: its name and routes, firewall rules, and ports.
		rows, err := models.Select[int64](u.Ctx, `SELECT node_cluster_id FROM nodes WHERE node_cluster_id IS NOT NULL AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)
 UNION SELECT node_cluster_id FROM node_firewall_rules WHERE source_workload_id=$1 OR destination_workload_id=$1
 UNION SELECT node_cluster_id FROM node_published_ports WHERE node_workload_id=$1
 UNION SELECT s.node_cluster_id FROM node_stacks s JOIN node_workloads w ON w.node_stack_id=s.id WHERE w.id=$1`, id)
		if err != nil {
			return err
		}
		clusters := make([]int64, len(rows))
		for i, row := range rows {
			clusters[i] = *row
		}
		slices.Sort(clusters)
		for _, cluster := range clusters {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
				return err
			}
		}
		if OnStackServiceDeleted != nil {
			if err := OnStackServiceDeleted(u, id); err != nil {
				return err
			}
		}
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
		if err != nil || workload == nil {
			return err
		}
		for _, table := range []string{"environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2",
			"ssl_certificates WHERE resource_type=$1 AND resource_id=$2", "taggables WHERE taggable_type=$1 AND taggable_id=$2"} {
			if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+table, workloadClass, id); err != nil {
				return err
			}
		}
		// This function does the work of the model events.
		if managed, err := models.Exists[models.ManagedDnsRecordReference](u.Ctx, "resource_type=$1 AND resource_id=$2", workloadClass, id); err != nil {
			return err
		} else if managed {
			u.Dispatch(handoff.Job{Class: `App\Jobs\ReleaseManagedDnsRecordsJob`, Args: handoff.Args{"resourceType": workloadClass, "resourceId": id}})
		}
		u.ClearSearchCache(workload.TeamID)
		if err := application.DeleteTasks(u, "node_workload_id=$1", id); err != nil {
			return err
		}
		if _, err := models.DeleteWhere[models.NodeWorkload](u.Ctx, "id=$1", id); err != nil {
			return err
		}
		for _, cluster := range clusters {
			if _, err := nodenetwork.Queue(u, cluster); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteBackupSchedules removes the database and volume backup schedules of a workload or a stack. When the volumes
// are deleted too, the S3 archives go with them; otherwise only the schedules go.
func deleteBackupSchedules(ctx context.Context, s *apiwrite.Service, owner string, id int64, deleteArchives bool) error {
	var databases, volumes []int64
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if owner == ofWorkload {
			if databases, err = models.Pluck[models.ScheduledDatabaseBackup, int64](u.Ctx, "id", "id",
				"database_type=$1 AND database_id=$2", `App\Models\NodeWorkload`, id); err != nil {
				return err
			}
		}
		if volumes, err = models.Pluck[models.ScheduledVolumeBackup, int64](u.Ctx, "id", "id",
			"backupable_type=$1 AND backupable_id IN (SELECT id FROM node_volumes WHERE "+owner+"=$2)", `App\Models\NodeVolume`, id); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	if len(databases) == 0 && len(volumes) == 0 {
		return nil
	}
	if deleteArchives {
		d := &live.Deps{DB: s.Effects.Writer, HTTP: s.HTTP, Write: s, Key: s.Crypt, Now: s.Clock}
		for _, id := range databases {
			executions, err := models.Pluck[models.ScheduledDatabaseBackupExecution, int64](s.Context(ctx), "id", "id",
				"scheduled_database_backup_id=$1", id)
			if err != nil {
				return err
			}
			for _, execution := range executions {
				if err := backupstorage.Database.DeleteCopies(ctx, d, execution); err != nil {
					log.Printf("workload: cannot delete the S3 copies of database backup execution %d: %v", execution, err)
				}
			}
		}
		for _, id := range volumes {
			executions, err := models.Pluck[models.ScheduledVolumeBackupExecution, int64](s.Context(ctx), "id", "id",
				"scheduled_volume_backup_id=$1", id)
			if err != nil {
				return err
			}
			for _, execution := range executions {
				if err := backupstorage.Volume.DeleteCopies(ctx, d, execution); err != nil {
					log.Printf("workload: cannot delete the S3 copies of volume backup execution %d: %v", execution, err)
				}
			}
		}
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, id := range databases {
			if _, err := models.DeleteWhere[models.ScheduledDatabaseBackup](u.Ctx, "id=$1", id); err != nil {
				return err
			}
		}
		for _, id := range volumes {
			if _, err := models.DeleteWhere[models.ScheduledVolumeBackup](u.Ctx, "id=$1", id); err != nil {
				return err
			}
		}
		return nil
	})
}
