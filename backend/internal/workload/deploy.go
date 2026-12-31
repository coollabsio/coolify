package workload

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodeimage"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/registrylogins"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/google/uuid"
	"go.laravel.com/crypt"
)

// Deployment is the answer to a user who deploys.
type Deployment struct {
	Operation *models.NodeOperation
	Created   bool // False when this revision is being deployed already.
	Queued    bool // The new revision starts after Operation, which deploys another one.
}

// Deploy makes a revision and a queued operation, and starts DeployNodeWorkloadJob.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. requester is
// the user. Errors for the user are a *Refusal.
func Deploy(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workload int64, requester *int64) (*Deployment, error) {
	return DeployIn(ctx, s, link, workload, requester, "")
}

// DeployIn is Deploy for a notification group. It takes over a running deployment of the same revision.
func DeployIn(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workload int64, requester *int64, group string) (*Deployment, error) {
	var image string
	var login *registrylogins.Secret
	pull := "newer"
	var node *models.Node
	var cluster *models.NodeCluster
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		placed, err := onlyPlacement(u.Ctx, workload)
		if err != nil {
			return err
		}
		if node, err = models.First[models.Node](u.Ctx, "", "id=$1", placed.Node); err != nil || node == nil {
			return err
		}
		if node.NodeClusterID != nil {
			if cluster, err = models.First[models.NodeCluster](u.Ctx, "", "id=$1", *node.NodeClusterID); err != nil {
				return err
			}
		}
		stored, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workload)
		if err != nil {
			return err
		}
		revision, err := latestRevision(u.Ctx, workload)
		if err != nil || stored == nil || revision == nil {
			return err
		}
		if stored.SourceType != "image" {
			pull = "missing" // The image of a build never changes, and it can be only on the servers.
			return nil
		}
		image = text(revision.Image)
		login, err = imageLogin(u, s.Crypt, node, stored, image)
		if _, refused := refused(err); refused {
			return nil // The deployment checks the credential again and tells the user why it cannot run.
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var info imageInfo
	if image != "" {
		// Sentinel pulls the image itself and tells when that fails, so a deployment also works without this answer.
		if info, err = inspectImage(ctx, s, image, login); err != nil {
			log.Printf("workload: cannot read an image before its deployment: %v", err)
		}
	}
	if node != nil && cluster != nil {
		refreshStale(ctx, s, link, cluster, node)
	}
	var deployment *Deployment
	err = s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		deployment, err = queueDeployment(u, s.Crypt, request{workload: workload, requester: requester, pull: pull, image: info, group: group})
		return err
	})
	return deployment, err
}

// onlyPlacement is where the workload runs. More replicas need a rollout, which does not exist here yet.
func onlyPlacement(ctx context.Context, workload int64) (*placement, error) {
	placed, err := placements(ctx, "node_workload_id=$1", workload)
	switch {
	case err != nil:
		return nil, err
	case len(placed) == 0:
		return nil, refuse("The resource is not placed on a server.")
	case len(placed) > 1:
		return nil, refuse("The resource has more than one replica. This version of Coolify cannot deploy that to a cluster yet.")
	}
	return placed[0], nil
}

type request struct {
	workload  int64
	revision  *int64 // Nil makes the current one.
	requester *int64
	pull      string // "newer" pulls a changed tag again.
	image     imageInfo
	group     string // Of the notification. Empty makes a new one.
}

func queueDeployment(u *apiwrite.Unit, key *crypt.Encrypter, r request) (*Deployment, error) {
	placed, err := onlyPlacement(u.Ctx, r.workload)
	if err != nil {
		return nil, err
	}
	node, err := models.Lock[models.Node](u.Ctx, placed.Node)
	if err != nil {
		return nil, err
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, r.workload)
	if err != nil {
		return nil, err
	}
	if node == nil || workload == nil || node.TeamID != workload.TeamID {
		return nil, refuse("The resource is not placed on a server.")
	}
	if err := unsupported(u.Ctx, key, workload); err != nil {
		return nil, err
	}
	if supported, known := clusternode.Supports(node, reconcileCapability); known && !supported {
		return nil, refuse("Upgrade Sentinel on server %s to deploy resources.", node.Name)
	}
	if workload.RegistryCredentialID != nil && workload.SourceType == "image" {
		if supported, known := clusternode.Supports(node, protocol.CapabilityWorkloadRegistryAuth); known && !supported {
			return nil, refuse("Upgrade Sentinel on server %s to deploy resources.", node.Name)
		}
	}
	if wrong := mismatch(node, r.image); wrong != "" {
		return nil, refuse("%s Coolify does not emulate another CPU architecture.", wrong)
	}
	var revision *models.NodeWorkloadRevision
	if r.revision != nil {
		revision, err = models.First[models.NodeWorkloadRevision](u.Ctx, "", "id=$1 AND node_workload_id=$2", *r.revision, workload.ID)
	} else {
		revision, err = currentRevision(u, key, workload)
	}
	if err != nil {
		return nil, err
	}
	if revision == nil {
		return nil, refuse("The revision to deploy no longer exists.")
	}
	configuration, err := openMap(key, &revision.Configuration)
	if err != nil {
		return nil, err
	}
	if err := mayDeploy(u, workload, configuration, r.requester); err != nil {
		return nil, err
	}
	if supported, _ := clusternode.Supports(node, resourcesCapability); !supported && !apiwrite.Blank(configuration.Get("resources")) {
		return nil, refuse("This server does not support workload resource settings. Upgrade Sentinel and try again.")
	}

	active, err := activeOperation(u.Ctx, node.ID, workload.ID, placed.Instance)
	if err != nil {
		return nil, err
	}
	if active != nil {
		if active.NodeWorkloadRevisionID != nil && *active.NodeWorkloadRevisionID == revision.ID && active.CommandType == deployCommand {
			if strings.HasPrefix(r.group, StackGroup) {
				if err := models.Update(u.Ctx, active, apiwrite.M("notification_group", r.group)); err != nil {
					return nil, err
				}
			}
			return &Deployment{Operation: active}, nil
		}
		// Only the newest request waits. The first request of a revision keeps its user.
		if apiwrite.Int(object(active.PendingDeployment).Get("revision_id")) != revision.ID {
			pending := apiwrite.M("revision_id", revision.ID, "pull_policy", r.pull, "requested_by", plain(r.requester), "instance", placed.Instance,
				"notification_group", optional(r.group))
			if err := models.Update(u.Ctx, active, apiwrite.M("pending_deployment", pending)); err != nil {
				return nil, err
			}
		}
		return &Deployment{Operation: active, Queued: true}, nil
	}

	var cluster *models.NodeCluster
	if node.NodeClusterID != nil {
		if cluster, err = models.First[models.NodeCluster](u.Ctx, "", "id=$1", *node.NodeClusterID); err != nil {
			return nil, err
		}
	}
	if err := accepts(u.Ctx, key, cluster, node, workload, u.Now()); err != nil {
		return nil, err
	}
	if err := models.Update(u.Ctx, workload, apiwrite.M("desired_state", running)); err != nil {
		return nil, err
	}
	values := apiwrite.M("revision_uuid", revision.UUID, "configuration_hash", revision.ConfigurationHash, "pull_policy", r.pull, "instance", placed.Instance)
	if r.pull == "newer" && r.image.digest != "" {
		values.Set("image_digest", r.image.digest) // A rollback to this deployment uses it, because a tag can move.
	}
	group := cmp.Or(r.group, uuid.New().String())
	operation, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
		Node: node.ID, Workload: &workload.ID, Revision: &revision.ID, Requester: r.requester, Command: deployCommand,
		Key: fmt.Sprintf("deploy:%s:%s:%s", node.UUID, revision.UUID, uuid.New()), Request: values, Group: &group,
	})
	if err != nil {
		return nil, err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DeployNodeWorkloadJob`, Args: handoff.Args{"operationId": operation.ID}})
	return &Deployment{Operation: operation, Created: true}, nil
}

// activeOperation is the operation that changes the containers of the placement now.
func activeOperation(ctx context.Context, node, workload, instance int64) (*models.NodeOperation, error) {
	operations, err := models.List[models.NodeOperation](ctx, "id DESC", "node_id=$1 AND node_workload_id=$2 AND command_type IN ($3, $4) AND status IN ('queued','dispatched','running','verifying','uncertain')",
		node, workload, deployCommand, lifecycleCommand)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(operations, func(operation *models.NodeOperation) bool { return operationInstance(operation) == instance })
	if at < 0 {
		return nil, nil
	}
	return models.Lock[models.NodeOperation](ctx, operations[at].ID)
}

func operationInstance(operation *models.NodeOperation) int64 {
	return max(1, apiwrite.Int(object(&operation.Request).Get("instance")))
}

// finish ends an operation and starts the deployment that waits for it. The caller holds the lock of the Node.
func finish(u *apiwrite.Unit, id int64, to string, columns *apiwrite.Map) error {
	operation, err := clusternode.Transition(u, id, to, columns)
	if err != nil {
		return err
	}
	notifyEnd(u, operation)
	if operation.NodeWorkloadID != nil {
		if err := ContinueStack(u, *operation.NodeWorkloadID); err != nil {
			return err
		}
	}
	pending := object(operation.PendingDeployment)
	revision := apiwrite.Int(pending.Get("revision_id"))
	if revision == 0 || operation.NodeWorkloadID == nil {
		return nil
	}
	if err := models.Update(u.Ctx, operation, apiwrite.M("pending_deployment", nil)); err != nil {
		return err
	}
	next := request{workload: *operation.NodeWorkloadID, revision: &revision, pull: apiwrite.String(pending.Get("pull_policy")), group: apiwrite.String(pending.Get("notification_group"))}
	if pending.Get("requested_by") != nil { // The root user has the ID 0.
		user := apiwrite.Int(pending.Get("requested_by"))
		next.requester = &user
	}
	err = u.Savepoint(func() error {
		_, err := queueDeployment(u, u.Crypt, next)
		return err
	})
	refusal, ok := refused(err)
	if !ok {
		return err
	}
	// The user who queued it is gone, so the deployment list tells why it did not start.
	exists, err := models.Exists[models.NodeWorkloadRevision](u.Ctx, "id=$1", revision)
	if err != nil || !exists {
		return err
	}
	group := cmp.Or(next.group, uuid.New().String())
	failed, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
		Node: operation.NodeID, Workload: operation.NodeWorkloadID, Revision: &revision, Requester: next.requester, Command: deployCommand,
		Key: fmt.Sprintf("deploy:pending:%s", operation.UUID), Request: apiwrite.M("pull_policy", next.pull, "instance", operationInstance(operation)), Group: &group,
	})
	if err != nil {
		return err
	}
	if failed, err = clusternode.Transition(u, failed.ID, clusternode.Failed, apiwrite.M("error", "The queued deployment did not start: "+refusal.Message)); err != nil {
		return err
	}
	notifyEnd(u, failed)
	return nil
}

// The states of the database that the job finds when it runs again after a stop of the worker.
var errNothingToDo = errors.New("the operation is not waiting for this job")

const (
	offlineText = "Sentinel is not connected. It applies the change when it connects again."
	stoppedText = "The deployment worker stopped before dispatch."
)

// Run is DeployNodeWorkloadJob. It puts the revision into the desired set of the Node and sends the set. It ends when Sentinel has
// the set. Then Sentinel deploys on its own, and its statuses end the operation (StoreStatus), so a restart of Coolify does not
// matter. A second run sends the same entry again, which changes nothing on the Node.
func Run(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) error {
	var node *models.Node
	var cluster *models.NodeCluster
	var workload int64
	var image string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1 AND command_type=$2 AND status IN ('queued','dispatched')", id, deployCommand)
		if err != nil || operation == nil {
			return err
		}
		if operation.NodeWorkloadID != nil && operation.NodeWorkloadRevisionID != nil {
			revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", "id=$1", *operation.NodeWorkloadRevisionID)
			if err != nil {
				return err
			}
			if revision != nil {
				workload, image = *operation.NodeWorkloadID, text(revision.Image)
			}
		}
		if node, err = models.First[models.Node](u.Ctx, "", "id=$1", operation.NodeID); err != nil || node == nil || node.NodeClusterID == nil {
			return err
		}
		cluster, err = models.First[models.NodeCluster](u.Ctx, "", "id=$1", *node.NodeClusterID)
		return err
	})
	if err != nil || node == nil {
		return err
	}
	if cluster != nil && nodenetwork.Connected(node) {
		refreshStale(ctx, s, link, cluster, node)
		if !nodenetwork.HasApplied(node, cluster.DesiredRevision) {
			// The container needs the network and its name. prepare refuses a Node whose network does not work.
			if err := applyNetwork(ctx, s, link, cluster.ID, node.ID); err != nil {
				log.Printf("workload: the network of server %d is not current before a deployment: %v", node.ID, err)
			}
		}
		// Sentinel cannot pull an image that only the servers of the cluster have.
		err := nodeimage.Copy(ctx, s, link, node, workload, image)
		if reason, ok := errors.AsType[nodeimage.Error](err); ok {
			return fail(ctx, s, link, node.ID, id, string(reason))
		}
		if err != nil {
			return err
		}
	}

	result, err := changeSet(ctx, s, link, node.ID, func(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) (setChange, error) {
		return prepare(u, s.Crypt, cluster, node, id)
	})
	return sent(ctx, s, link, node.ID, id, result, err)
}

// sent moves the operation after its set went to Sentinel.
func sent(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node, id int64, result setResult, err error) error {
	var failure *nodelink.Failure
	refusal, isRefusal := refused(err)
	switch {
	case errors.Is(err, errNothingToDo):
		return nil
	case isRefusal:
		return fail(ctx, s, link, node, id, refusal.Message)
	case errors.As(err, &failure):
		return fail(ctx, s, link, node, id, "Sentinel refused the change: "+failure.Message)
	case errors.Is(err, nodelink.ErrUnsupported):
		return fail(ctx, s, link, node, id, "Upgrade Sentinel on this server to deploy resources.")
	case err != nil:
		return err
	case !result.sent:
		return whileDispatched(ctx, s, node, id, clusternode.Uncertain, apiwrite.M("error", offlineText))
	case !result.accepted:
		return fail(ctx, s, link, node, id, "Sentinel did not accept the workloads of this server. It lost workloads that this version of Coolify cannot send again.")
	}
	return whileDispatched(ctx, s, node, id, clusternode.Running, nil)
}

func applyNetwork(ctx context.Context, s *apiwrite.Service, link nodelink.Link, cluster, node int64) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	return nodenetwork.Reconcile(ctx, s, link, cluster, node)
}

// prepare writes the entry of the deployment. It stores the entry before, for a deployment that Sentinel does not accept.
func prepare(u *apiwrite.Unit, key *crypt.Encrypter, cluster *models.NodeCluster, node *models.Node, id int64) (setChange, error) {
	found, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", id)
	if err != nil {
		return setChange{}, err
	}
	if found == nil || found.NodeWorkloadID == nil || found.NodeWorkloadRevisionID == nil {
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
	if workload == nil || operation == nil {
		return setChange{}, errNothingToDo
	}
	instance := operationInstance(operation)
	entry, err := models.Load[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node.ID, workload.ID, instance)
	if err != nil {
		return setChange{}, err
	}
	name := setID(workload.UUID, instance)
	change := setChange{puts: []string{name}}
	switch {
	case operation.Status == clusternode.Dispatched && entry != nil && entry.NodeOperationID != nil && *entry.NodeOperationID == operation.ID:
		return change, nil // The worker stopped after this function.
	case operation.Status != clusternode.Queued:
		return setChange{}, errNothingToDo
	}

	placed, err := placements(u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", node.ID, workload.ID, instance)
	if err != nil {
		return setChange{}, err
	}
	if len(placed) == 0 || workload.TeamID != node.TeamID {
		return setChange{}, refuse("The resource is not placed on this server.")
	}
	if err := unsupported(u.Ctx, key, workload); err != nil {
		return setChange{}, err
	}
	if err := accepts(u.Ctx, key, cluster, node, workload, u.Now()); err != nil {
		return setChange{}, err
	}
	if supported, _ := clusternode.Supports(node, reconcileCapability); !supported {
		return setChange{}, refuse("Upgrade Sentinel on server %s to deploy resources.", node.Name)
	}
	if !nodenetwork.Deployable(cluster, node) {
		return setChange{}, refuse("The cluster network of server %s is not ready. %s", node.Name, text(node.NetworkError))
	}

	revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", "id=$1", *operation.NodeWorkloadRevisionID)
	if err != nil || revision == nil {
		return setChange{}, orRefuse(err, "The revision to deploy no longer exists.")
	}
	login, err := imageLogin(u, key, node, workload, text(revision.Image))
	if err != nil {
		return setChange{}, err
	}
	if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadRegistryAuth); login != nil && !supported {
		return setChange{}, refuse("Upgrade Sentinel on server %s to use a private registry.", node.Name)
	}
	configuration, err := openMap(key, &revision.Configuration)
	if err != nil {
		return setChange{}, err
	}
	if err := ensureRevisionCapabilities(u, key, node, workload, configuration, revision); err != nil {
		return setChange{}, err
	}
	if err := pinVolumes(u, node, workload, configuration); err != nil {
		return setChange{}, err
	}
	writableVolume := false
	if mounts, ok := configuration.Get("volumes").([]any); ok {
		for _, item := range mounts {
			if mount, ok := item.(*apiwrite.Map); ok && mount != nil && !apiwrite.Bool(mount.Get("read_only")) {
				writableVolume = true
			}
		}
	}
	containers, err := models.List[models.NodeContainer](u.Ctx, "runtime_created_at DESC NULLS LAST, id DESC", "node_id=$1 AND node_workload_id=$2 AND is_managed", node.ID, workload.ID)
	if err != nil {
		return setChange{}, err
	}
	plan := planSlots(node, name, entry, containers, !writableVolume)
	address, err := ensureAddress(u, node, placed[0], plan.slot)
	if err != nil {
		return setChange{}, err
	}
	named, err := ensureDNSName(u.Ctx, cluster.ID, workload)
	if err != nil {
		return setChange{}, err
	}
	var networkRevision int64
	if address || named {
		if networkRevision, err = nodenetwork.Queue(u, cluster.ID); err != nil {
			return setChange{}, err
		}
		if workload.NodeStackID == nil && (!address || workload.IsOutboundEnabled && len(nodenetwork.Routes(workload)) == 0) {
			// Only the firewall must know a new address before the container starts: to block it, or to let the ingress reach it. The other
			// services of a stack call a new container at once, by its name.
			networkRevision = 0
		}
	}

	values := apiwrite.M("node_workload_revision_id", *operation.NodeWorkloadRevisionID, "node_operation_id", operation.ID, "desired_state", running,
		"container_slot", plan.slot, "replaces_slot", optional(plan.replaces), "network_revision", networkRevision,
		"pull_policy", apiwrite.String(object(&operation.Request).Get("pull_policy")), "redeploy", true)
	result := object(operation.Result)
	result.Set("previous_set_entry", storedEntry(entry))
	result.Set("command_id", operation.UUID)
	result.Set("converged_by", "sentinel")
	result.Set("name", containerName(name, plan.slot))
	if entry != nil {
		values.Set("status", nil)
		values.Set("status_reason", nil)
		values.Set("status_at", nil)
		err = models.Update(u.Ctx, entry, values)
	} else {
		values.Set("node_id", node.ID)
		values.Set("node_workload_id", workload.ID)
		values.Set("instance", instance)
		_, err = models.Create[models.NodeWorkloadSetEntry](u.Ctx, values)
	}
	if err != nil {
		return setChange{}, err
	}
	sent := object(&operation.Request)
	sent.Set("container", apiwrite.M("slot", plan.slot, "replaces", optional(plan.replaces)))
	_, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, apiwrite.M("request", sent, "result", result))
	return change, err
}

// storedEntry has the columns that restore needs, with the names that PHP uses.
func storedEntry(entry *models.NodeWorkloadSetEntry) any {
	if entry == nil {
		return nil
	}
	return apiwrite.M("node_workload_revision_id", entry.NodeWorkloadRevisionID, "node_operation_id", plain(entry.NodeOperationID), "desired_state", entry.DesiredState,
		"container_slot", entry.ContainerSlot, "replaces_slot", plain(entry.ReplacesSlot), "network_revision", entry.NetworkRevision,
		"pull_policy", entry.PullPolicy, "redeploy", entry.Redeploy)
}

// whileDispatched moves the operation when no status of Sentinel moved it before.
func whileDispatched(ctx context.Context, s *apiwrite.Service, node, id int64, to string, columns *apiwrite.Map) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.Node](u.Ctx, node)
		if err != nil || locked == nil {
			return err
		}
		operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
		if err != nil || operation == nil || operation.Status != clusternode.Dispatched {
			return err
		}
		if columns == nil {
			result := object(operation.Result)
			result.Set("workload_set_generation", locked.WorkloadSetGeneration)
			columns = apiwrite.M("result", result)
		}
		_, err = clusternode.Transition(u, id, to, columns)
		return err
	})
}

// fail ends the operation with a text for the user, and gives the Node the entry from before the deployment.
func fail(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node, id int64, reason string) error {
	return end(ctx, s, link, node, id, clusternode.Failed, reason)
}

func end(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node, id int64, to, reason string) error {
	if done, err := endUnsent(ctx, s, node, id, to, reason); done || err != nil {
		return err
	}
	ended := false
	_, err := changeSet(ctx, s, link, node, func(u *apiwrite.Unit, _ *models.NodeCluster, _ *models.Node) (setChange, error) {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
		if err != nil {
			return setChange{}, err
		}
		if operation == nil || clusternode.Final(operation.Status) {
			return setChange{}, errNothingToDo
		}
		change, err := restore(u, operation)
		if err != nil {
			return setChange{}, err
		}
		ended = true
		return change, finish(u, id, to, apiwrite.M("error", clusternode.Limit(reason, 2000)))
	})
	if errors.Is(err, errNothingToDo) {
		return nil
	}
	if ended && err != nil {
		// The operation has its end. Sentinel reports another set, and SyncSet sends this one again.
		log.Printf("workload: cannot send the set of server %d after a failed deployment: %v", node, err)
		return nil
	}
	return err
}

// endUnsent ends an operation that never changed the set.
func endUnsent(ctx context.Context, s *apiwrite.Service, node, id int64, to, reason string) (done bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.Node](u.Ctx, node); err != nil {
			return err
		}
		operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
		if err != nil {
			return err
		}
		if operation == nil || clusternode.Final(operation.Status) {
			done = true
			return nil
		}
		if object(operation.Result).Has("previous_set_entry") {
			return nil
		}
		done = true
		return finish(u, id, to, apiwrite.M("error", clusternode.Limit(reason, 2000)))
	})
	return done, err
}

// restore puts back the entry from before the operation, when the entry still belongs to the operation.
func restore(u *apiwrite.Unit, operation *models.NodeOperation) (change setChange, err error) {
	result := object(operation.Result)
	if !result.Has("previous_set_entry") || operation.NodeWorkloadID == nil {
		return change, nil
	}
	instance := operationInstance(operation)
	entry, err := models.Load[models.NodeWorkloadSetEntry](u.Ctx, "node_id=$1 AND node_workload_id=$2 AND instance=$3", operation.NodeID, *operation.NodeWorkloadID, instance)
	if err != nil || entry == nil || entry.NodeOperationID == nil || *entry.NodeOperationID != operation.ID {
		return change, err
	}
	workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *operation.NodeWorkloadID)
	if err != nil || workload == nil {
		return change, err
	}
	id := setID(workload.UUID, instance)
	previous, ok := result.Get("previous_set_entry").(*apiwrite.Map)
	if !ok {
		// The first deployment. Sentinel forgets the workload and keeps what it started, so that its logs stay.
		return setChange{releases: []string{id}}, models.Delete(u.Ctx, entry)
	}
	revision, err := models.Exists[models.NodeWorkloadRevision](u.Ctx, "id=$1", apiwrite.Int(previous.Get("node_workload_revision_id")))
	if err != nil || !revision {
		return change, err
	}
	values := apiwrite.M("status", nil, "status_reason", nil, "status_at", nil)
	for _, column := range previous.Keys() {
		values.Set(column, previous.Get(column))
	}
	return setChange{puts: []string{id}}, models.Update(u.Ctx, entry, values)
}

// JobStopped is the end of DeployNodeWorkloadJob after its last try. An operation that Sentinel can have stays as it is, because the
// answer to the next set, or RecoverStale, ends it.
func JobStopped(ctx context.Context, s *apiwrite.Service, id int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", id)
		if err != nil || found == nil {
			return err
		}
		if _, err := models.Lock[models.Node](u.Ctx, found.NodeID); err != nil {
			return err
		}
		operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
		if err != nil || operation == nil || operation.Status != clusternode.Queued {
			return err
		}
		return finish(u, id, clusternode.Failed, apiwrite.M("error", stoppedText))
	})
}
