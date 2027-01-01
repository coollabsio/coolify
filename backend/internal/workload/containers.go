package workload

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	containersTime = 30 * time.Second
	maxContainers  = 10000

	stateManaged      = "managed"
	stateExternal     = "external"     // Not from Coolify.
	stateUnrecognized = "unrecognized" // Has labels of Coolify, but not of a workload of this Node.
)

// RefreshContainers reads the containers of a Node and stores them.
func RefreshContainers(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node *models.Node) error {
	call, cancel := context.WithTimeout(ctx, containersTime)
	defer cancel()
	result, err := nodelink.Send(call, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityContainerList, Payload: &controlv1.Command_ContainerList{ContainerList: &controlv1.ContainerListRequest{}},
	})
	if err != nil {
		return err
	}
	list := result.GetContainerList()
	if list == nil || len(list.Containers) > maxContainers {
		return errors.New("Sentinel sent no usable list of containers")
	}
	observed := time.UnixMilli(result.ObservedAtUnixMs).UTC().Truncate(time.Second)
	return s.InTx(ctx, func(u *apiwrite.Unit) error { return storeContainers(u, node.ID, list, observed) })
}

func storeContainers(u *apiwrite.Unit, id int64, list *controlv1.ContainerListResult, observed time.Time) error {
	node, err := models.Lock[models.Node](u.Ctx, id)
	if err != nil || node == nil {
		return err
	}
	// Two reads can end in the wrong order. A stored time in the future means that the clock of the Node was wrong.
	stored, ok := phptime.Parse(apiwrite.String(clusternode.Metadata(node).Get("container_inventory_observed_at")))
	if ok && stored.After(observed) && !stored.After(u.Now()) {
		return nil
	}
	owners, err := newOwners(u, node, list.Containers)
	if err != nil {
		return err
	}
	rows, err := models.List[models.NodeContainer](u.Ctx, "id", "node_id=$1", id)
	if err != nil {
		return err
	}
	known := map[string]*models.NodeContainer{}
	for _, row := range rows {
		known[row.RuntimeID] = row
	}
	for _, container := range list.Containers {
		runtime := clusternode.Limit(container.RuntimeId, 128)
		if runtime == "" {
			continue
		}
		values := containerValues(container, observed)
		state, workload, revision := owners.of(container.Labels)
		values.Set("management_state", state)
		values.Set("is_managed", state == stateManaged)
		values.Set("node_workload_id", workload)
		values.Set("node_workload_revision_id", revision)
		if row := known[runtime]; row != nil {
			delete(known, runtime)
			if err := models.UpdateQuietly(u.Ctx, row, values); err != nil {
				return err
			}
			continue
		}
		values.Set("node_id", id)
		values.Set("runtime_id", runtime)
		if _, err := models.CreateQuietly[models.NodeContainer](u.Ctx, values); err != nil {
			return err
		}
	}
	for _, row := range known {
		if _, err := models.DeleteWhere[models.NodeContainer](u.Ctx, "id=$1", row.ID); err != nil {
			return err
		}
	}
	volumes := []any{}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for _, volume := range list.Volumes {
			if !yield(clusternode.Limit(volume.Name, 255)) {
				return
			}
		}
	}) {
		volumes = append(volumes, name)
	}
	_, err = clusternode.MergeMetadata(u.Ctx, id, apiwrite.M("container_inventory_observed_at", phptime.ISO(observed)), apiwrite.M("volume_inventory", volumes))
	return err
}

func containerValues(container *controlv1.ContainerObservation, observed time.Time) *apiwrite.Map {
	labels := apiwrite.M()
	for _, name := range sortedLabels(container.Labels) {
		labels.Set(clusternode.Limit(name, 4096), clusternode.Limit(container.Labels[name], 4096))
	}
	ports := []any{}
	for _, port := range container.Ports {
		ports = append(ports, apiwrite.M("host_ip", plain(port.HostIp), "host_port", whole(port.HostPort), "container_port", int64(port.ContainerPort), "protocol", clusternode.Limit(port.Protocol, 20)))
	}
	at := func(ms *int64) any {
		if ms == nil || *ms <= 0 {
			return nil
		}
		return time.UnixMilli(*ms).UTC()
	}
	var health any
	if container.HealthStatus != nil {
		health = optional(clusternode.Limit(*container.HealthStatus, 100))
	}
	return apiwrite.M("name", clusternode.Limit(container.Name, 255), "image", clusternode.Limit(container.Image, 255), "state", clusternode.Limit(container.State, 100),
		"health_status", health, "restart_count", whole(container.RestartCount), "exit_code", whole(container.ExitCode), "ports", ports, "labels", labels,
		"runtime_created_at", at(container.CreatedAtUnixMs), "runtime_started_at", at(container.StartedAtUnixMs), "observed_at", observed)
}

func whole[N int32 | uint32](value *N) any {
	if value == nil {
		return nil
	}
	return int64(*value)
}

func sortedLabels(labels map[string]string) []string {
	names := make([]string, 0, len(labels))
	for name := range labels {
		names = append(names, name)
	}
	slices.SortFunc(names, cmp.Compare[string])
	return names
}

// owners finds the workload of a container from its labels. Anyone on the Node can set labels, so the workload must be placed there.
type owners struct {
	instance  string
	workloads map[string]*models.NodeWorkload
	revisions map[string]*models.NodeWorkloadRevision
	placed    []*placement
}

func newOwners(u *apiwrite.Unit, node *models.Node, containers []*controlv1.ContainerObservation) (*owners, error) {
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil {
		return nil, err
	}
	o := &owners{workloads: map[string]*models.NodeWorkload{}, revisions: map[string]*models.NodeWorkloadRevision{}}
	if settings != nil {
		o.instance = text(settings.InstanceUUID)
	}
	if o.placed, err = placements(u.Ctx, "node_id=$1", node.ID); err != nil {
		return nil, err
	}
	workloads, err := models.ListOwned[models.NodeWorkload](u.Ctx, node.TeamID, "id", "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$2)", node.ID)
	if err != nil {
		return nil, err
	}
	for _, workload := range workloads {
		o.workloads[workload.UUID] = workload
	}
	var uuids []string
	for _, container := range containers {
		if uuid := container.Labels["coolify.revision"]; uuid != "" {
			uuids = append(uuids, clusternode.Limit(uuid, 255))
		}
	}
	if len(uuids) == 0 {
		return o, nil
	}
	revisions, err := models.List[models.NodeWorkloadRevision](u.Ctx, "id", "uuid=ANY($1)", uuids)
	for _, revision := range revisions {
		o.revisions[revision.UUID] = revision
	}
	return o, err
}

func (o *owners) of(labels map[string]string) (state string, workloadID, revisionID any) {
	ours := false
	for name := range labels {
		ours = ours || strings.HasPrefix(name, "coolify.")
	}
	if !ours {
		return stateExternal, nil, nil
	}
	uuid, instance := splitSetID(labels["coolify.workload"])
	workload, revision := o.workloads[uuid], o.revisions[labels["coolify.revision"]]
	if o.instance == "" || labels["coolify.managed"] != "true" || labels["coolify.instance"] != o.instance || instance > 1 && labels["coolify.replica-of"] != uuid ||
		workload == nil || revision == nil || revision.NodeWorkloadID != workload.ID ||
		!slices.ContainsFunc(o.placed, func(p *placement) bool { return p.Workload == workload.ID && p.Instance == instance }) {
		return stateUnrecognized, nil, nil
	}
	return stateManaged, workload.ID, revision.ID
}
