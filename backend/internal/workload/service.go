package workload

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/domains"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/models"
)

// This file has what package nodestack needs to make and change the services of a stack.

// StackGroup starts the notification group of the deployments of a stack, before the UUID of the stack deployment.
const StackGroup = "stack:"

// OnStackDomains changes the generated variables of a stack after a user changed the domains of its service. Package nodestack sets it,
// because it reads the Compose file. The caller holds the lock of LockDomains.
var OnStackDomains func(u *apiwrite.Unit, service *models.NodeWorkload, previous []nodenetwork.Route) error

// OnStackServiceDeleted removes a deleted service from the Compose file of its stack. Package nodestack sets it, because it reads the
// Compose file. The caller runs it in the transaction of deleteRecords, after the locks of the clusters and before the lock of the workload.
var OnStackServiceDeleted func(u *apiwrite.Unit, id int64) error

// ContinueStack starts the next step of the stack deployment that waits for a service.
func ContinueStack(u *apiwrite.Unit, service int64) error {
	stacks, err := models.Pluck[models.NodeStackDeployment, int64](u.Ctx, "node_stack_id", "id",
		"status='deploying' AND node_stack_id=(SELECT node_stack_id FROM node_workloads WHERE id=$1)", service)
	for _, stack := range stacks {
		u.Dispatch(StackJob(stack))
	}
	return err
}

func StackJob(stack int64) handoff.Job {
	return handoff.Job{Class: `App\Jobs\DeployNodeStackJob`, Args: handoff.Args{"stackId": stack}}
}

// Target reads the cluster and the environment of a new resource, and refuses a pair of two teams.
func Target(ctx context.Context, cluster, environment int64) (*models.NodeCluster, *models.Environment, error) {
	return target(ctx, Input{ClusterID: cluster, EnvironmentID: environment})
}

// Architectures asks the registries for the CPU architectures of the images. An image without an answer has no entry. A missing image is a
// *Refusal. Call it without an open transaction.
func Architectures(ctx context.Context, s *apiwrite.Service, images []string) (map[string][]string, error) {
	var group sync.WaitGroup
	var mu sync.Mutex
	found, failures, slots := map[string][]string{}, []error{}, make(chan struct{}, 5)
	for _, image := range images {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			info, err := inspectImage(ctx, s, image, nil)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, errImageMissing):
				failures = append(failures, refuse("The image %s does not exist. Check its name and tag.", image))
			case err == nil:
				found[image] = info.architectures
			case !errors.Is(err, errImagePrivate) && ctx.Err() == nil:
				log.Printf("workload: cannot read the architectures of an image: %v", err)
			}
		})
	}
	group.Wait()
	if len(failures) > 0 {
		return nil, failures[0]
	}
	return found, ctx.Err()
}

// RefreshNodes reads the usage of the Nodes again when it is too old for a placement. Call it without an open transaction.
func RefreshNodes(ctx context.Context, s *apiwrite.Service, cluster *models.NodeCluster, nodes []*models.Node) {
	var group sync.WaitGroup
	for _, node := range nodes {
		group.Go(func() { refreshStale(ctx, s, clusternode.Link(), cluster, node) })
	}
	group.Wait()
}

// SelectNode finds and locks the Node for new resources: the given one, or the one with the most free memory. Nil architectures fit every
// Node. The caller holds the lock of the cluster.
func SelectNode(u *apiwrite.Unit, cluster *models.NodeCluster, node *int64, actor clusternode.Actor, architectures []string) (*models.Node, error) {
	input := Input{NodeID: node}
	if actor != nil {
		input.MayPlace = MayPlace(actor)
	}
	selected, err := selectNode(u.Ctx, u.Crypt, cluster, input, imageInfo{architectures: architectures}, u.Now())
	if err != nil {
		return nil, err
	}
	return models.Lock[models.Node](u.Ctx, selected.ID)
}

// Place puts a new workload on a Node, with its address and its internal name. The caller queues a network revision.
func Place(u *apiwrite.Unit, cluster, workload int64, node *models.Node) error {
	if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1, $2, 1, $3, $3)",
		workload, node.ID, u.Now()); err != nil {
		return err
	}
	if _, err := ensureAddress(u, node, &placement{Workload: workload, Node: node.ID, Instance: 1}, mainSlot); err != nil {
		return err
	}
	stored, err := models.Find[models.NodeWorkload](u.Ctx, workload)
	if err != nil {
		return err
	}
	_, err = EnsureDNSName(u.Ctx, cluster, stored)
	return err
}

// CreateService stores a stopped service of a stack. Without an image, its first build adds the image to its revision.
func CreateService(u *apiwrite.Unit, environment int64, name, image string, columns, configuration *apiwrite.Map) (*models.NodeWorkload, error) {
	name, err := uniqueName(u.Ctx, environment, name)
	if err != nil {
		return nil, err
	}
	columns.Set("environment_id", environment)
	columns.Set("name", name)
	columns.Set("desired_state", stopped)
	service, err := models.Create[models.NodeWorkload](u.Ctx, columns)
	if err != nil {
		return nil, err
	}
	_, err = createRevision(u, service.ID, image, configuration, nil, nil)
	return service, err
}

// Revision is the latest revision of a workload with its configuration.
func Revision(u *apiwrite.Unit, workload int64) (*models.NodeWorkloadRevision, *apiwrite.Map, error) {
	latest, err := latestRevision(u.Ctx, workload)
	if err != nil || latest == nil {
		return nil, apiwrite.M(), err
	}
	configuration, err := openMap(u.Crypt, &latest.Configuration)
	return latest, configuration, err
}

// FirstRevision makes the first revision of a workload that has none.
func FirstRevision(u *apiwrite.Unit, workload int64, image string, configuration *apiwrite.Map) (*models.NodeWorkloadRevision, error) {
	return createRevision(u, workload, image, configuration, nil, nil)
}

// Revise makes a revision with another image or configuration, and with the variables of the latest one.
func Revise(u *apiwrite.Unit, latest *models.NodeWorkloadRevision, image string, configuration *apiwrite.Map) error {
	environment, err := openMap(u.Crypt, latest.Environment)
	if err != nil {
		return err
	}
	secrets, err := openMap(u.Crypt, latest.Secrets)
	if err != nil {
		return err
	}
	_, err = createRevision(u, latest.NodeWorkloadID, image, configuration, environment, secrets)
	return err
}

// LockDomains runs fn with one writer of domains at a time, so that two applications cannot get the same domain. It commits what the caller
// wrote before, and the work of fn.
func LockDomains(u *apiwrite.Unit, fn func() error) error {
	err := u.Block("node-workload-domains", time.Minute, 10*time.Second, fn)
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return refuse("Another change of domains is in progress. Try again in a few seconds.")
	}
	return err
}

// SetDomains saves the domains of a service. The caller holds the lock of LockDomains and queues a network revision. sees is
// SettingsChange.Sees.
func SetDomains(u *apiwrite.Unit, service *models.NodeWorkload, routes []nodenetwork.Route, sees func(domains.Place) (bool, error)) error {
	list, hosts, err := checkDomains(toDomains(routes))
	if err != nil {
		return err
	}
	if err := checkFree(u, service, hosts, sees); err != nil {
		return err
	}
	return models.Update(u.Ctx, service, apiwrite.M("domains", listOrNil(hosts), "domain_routes", listOrNil(list)))
}

// ServicePorts are the ports that a service publishes or wants to publish.
type ServicePorts struct {
	Service string
	Ports   []PortSpec
}

// PortConflict tells why the services cannot publish their ports, or is empty. The ports of the replaced workloads count as free.
func PortConflict(u *apiwrite.Unit, cluster *models.NodeCluster, services []ServicePorts, replaced []int64) (string, error) {
	owners := map[string]string{}
	for _, service := range services {
		for _, port := range service.Ports {
			name, key := PortLabel(port), fmt.Sprintf("%s/%d", port.Protocol, port.Host)
			if owner, taken := owners[key]; taken && owner == service.Service {
				return "The service " + owner + " publishes " + name + " twice.", nil
			} else if taken {
				return "The services " + owner + " and " + service.Service + " both publish " + name + ".", nil
			}
			owners[key] = service.Service
			if reason, err := unavailableReason(u, cluster, port, replaced...); err != nil || reason != "" {
				return "The service " + service.Service + " publishes " + name + ". " + reason, err
			}
		}
	}
	return "", nil
}

// MayOpenPorts refuses a user who cannot place resources on each server, because a published port opens on all of them.
func MayOpenPorts(u *apiwrite.Unit, cluster *models.NodeCluster, actor clusternode.Actor) error {
	if actor == nil {
		return nil
	}
	return ensureMayOpenOnCluster(u, cluster, actor)
}

// Ports are the published ports of a workload.
func Ports(ctx context.Context, workload int64) ([]PortSpec, error) {
	stored, err := models.List[models.NodePublishedPort](ctx, "protocol, host_port", "node_workload_id=$1", workload)
	list := make([]PortSpec, len(stored))
	for i, port := range stored {
		list[i] = specOf(port)
	}
	return list, err
}

// ReplacePorts changes the whole list of published ports. The caller checks PortConflict and calls QueueCluster.
func ReplacePorts(u *apiwrite.Unit, cluster, workload int64, ports []PortSpec) error {
	if _, err := models.DeleteWhere[models.NodePublishedPort](u.Ctx, "node_workload_id=$1", workload); err != nil {
		return err
	}
	for _, port := range ports {
		if _, err := models.Create[models.NodePublishedPort](u.Ctx, apiwrite.M("node_cluster_id", cluster, "node_workload_id", workload,
			"protocol", port.Protocol, "host_port", port.Host, "container_port", port.Container, "source_cidrs", listOrNil(port.Sources))); err != nil {
			return err
		}
	}
	return nil
}

// QueueCluster queues a network revision and a new workload set for each Node, which published ports need.
func QueueCluster(u *apiwrite.Unit, cluster int64) error { return queueCluster(u, cluster) }

// IsAdmin tells whether the user is an admin or owner of the team. A change without a user is trusted.
func IsAdmin(u *apiwrite.Unit, user *int64, team int64) (bool, error) {
	if user == nil {
		return true, nil
	}
	return isAdmin(u, *user, team)
}
