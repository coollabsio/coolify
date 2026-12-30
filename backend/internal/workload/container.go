package workload

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"github.com/google/uuid"
)

// loadLabels reads the values of the labels that come from other tables.
func (set *desiredSet) loadLabels(u *apiwrite.Unit) error {
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil {
		return err
	}
	if settings != nil {
		if text(settings.InstanceUUID) == "" {
			if err := models.UpdateQuietly(u.Ctx, settings, apiwrite.M("instance_uuid", uuid.New().String())); err != nil {
				return err
			}
		}
		set.instance = text(settings.InstanceUUID)
	}
	for _, e := range set.entries {
		if !e.complete {
			continue
		}
		project, environment, err := location(u.Ctx, e.workload)
		if err != nil {
			return err
		}
		var names [2]string
		if project != nil {
			names[0] = project.UUID
		}
		if environment != nil {
			names[1] = environment.UUID
		}
		set.locations[e.workload.ID] = names
	}
	return nil
}

func (set *desiredSet) put(e *entry) (*controlv1.WorkloadSetEntry, error) {
	desired := controlv1.WorkloadDesiredState_WORKLOAD_DESIRED_STATE_RUNNING
	if e.row.DesiredState != running {
		desired = controlv1.WorkloadDesiredState_WORKLOAD_DESIRED_STATE_STOPPED
	}
	container, err := set.container(e)
	put := &controlv1.WorkloadSetEntry{
		WorkloadId: e.id, RevisionId: e.revision.UUID, ConfigurationHash: e.revision.ConfigurationHash, DesiredState: desired,
		NetworkRevision: uint64(e.row.NetworkRevision), Deploy: container, Replaces: e.replaces(), OperationId: e.operation,
		EntryHash: e.hash, Redeploy: e.row.Redeploy,
	}
	if len(e.ports) > 0 {
		put.ReplacesContainerIp = e.replacesAddress()
	}
	for _, port := range e.ports {
		put.PublishedPorts = append(put.PublishedPorts, &controlv1.WorkloadPublishedPort{
			Protocol: port.Protocol, HostPort: uint32(port.Host), ContainerPort: uint32(port.Container), SourceCidrs: port.Sources,
		})
	}
	return put, err
}

func (set *desiredSet) container(e *entry) (*controlv1.WorkloadDeployRequest, error) {
	environment, err := openMap(set.key, e.revision.Environment)
	if err != nil {
		return nil, err
	}
	labels := apiwrite.M("coolify.managed", "true", "coolify.instance", set.instance, "coolify.workload", e.id, "coolify.replica-of", "",
		"coolify.revision", e.revision.UUID, "coolify.component", "main", "coolify.project", set.locations[e.workload.ID][0],
		"coolify.environment", set.locations[e.workload.ID][1])
	if e.row.Instance > 1 {
		labels.Set("coolify.replica-of", e.workload.UUID)
	}
	request := &controlv1.WorkloadDeployRequest{
		Name: containerName(e.id, e.row.ContainerSlot), Image: *e.revision.Image, PullPolicy: e.row.PullPolicy,
		RestartPolicy: apiwrite.String(e.configuration.Get("restart_policy")), NetworkName: "coolify-" + set.node.UUID,
		NetworkSubnet: text(set.node.WorkloadCIDR), ContainerIp: e.place.address(e.row.ContainerSlot), DnsServer: text(set.node.WireGuardIP),
	}
	if request.RestartPolicy == "" {
		request.RestartPolicy = "unless-stopped"
	}
	if command, ok := e.configuration.Get("command").([]any); ok {
		for _, word := range command {
			request.Command = append(request.Command, apiwrite.String(word))
		}
	}
	for _, name := range sortedKeys(environment) {
		request.Environment = append(request.Environment, &controlv1.WorkloadEnvironmentVariable{Key: name, Value: apiwrite.String(environment.Get(name))})
	}
	for _, name := range sortedKeys(labels) {
		if value := apiwrite.String(labels.Get(name)); value != "" {
			request.Labels = append(request.Labels, &controlv1.WorkloadLabel{Key: name, Value: value})
		}
	}
	resources := child(e.configuration, "resources")
	request.CpuLimit, request.CpuReservation = limit[float64](resources, "cpu_limit"), limit[float64](resources, "cpu_reservation")
	request.MemoryLimitBytes, request.MemoryReservationBytes = limit[uint64](resources, "memory_limit_bytes"), limit[uint64](resources, "memory_reservation_bytes")
	return request, nil
}

func limit[N float64 | uint64](resources *apiwrite.Map, name string) *N {
	value := apiwrite.Float(resources.Get(name))
	if value <= 0 {
		return nil
	}
	n := N(value)
	return &n
}

func sortedKeys(m *apiwrite.Map) []string { return slices.Sorted(slices.Values(m.Keys())) }

// slotPlan is the container of a deployment: its slot, and the slot of the running container that it replaces after it is healthy.
type slotPlan struct{ slot, replaces string }

func planSlots(node *models.Node, id string, current *models.NodeWorkloadSetEntry, containers []*models.NodeContainer) slotPlan {
	slot, runs := mainSlot, false
	if current != nil && current.DesiredState == running && text(current.Status) == "healthy" {
		// Newer than the inventory, which follows each minute.
		slot, runs = current.ContainerSlot, true
	} else {
		found := false
		for _, container := range containers { // The newest first. A running one wins.
			own := mainSlot
			switch container.Name {
			case containerName(id, mainSlot):
			case containerName(id, nextSlot):
				own = nextSlot
			default:
				continue
			}
			if runs = container.State == running; runs || !found {
				slot, found = own, true
			}
			if runs {
				break
			}
		}
	}
	if rolling, _ := clusternode.Supports(node, rollingCapability); !rolling || !runs {
		return slotPlan{slot: slot}
	}
	if slot == mainSlot {
		return slotPlan{slot: nextSlot, replaces: mainSlot}
	}
	return slotPlan{slot: mainSlot, replaces: nextSlot}
}
