package workload

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/noderuntime"
	"app/internal/phptime"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"go.laravel.com/crypt"
)

// NormalizeMountPath is CreateNodeVolume::normalizeMountPath().
func NormalizeMountPath(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "/") || strings.Contains(path, ",") || strings.Contains(path, "\x00") || len([]rune(path)) > 4096 {
		return "", false
	}
	var segments []string
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			return "", false
		}
		segments = append(segments, segment)
	}
	if len(segments) == 0 {
		return "", false
	}
	return "/" + strings.Join(segments, "/"), true
}

// pinVolumes is DispatchWorkloadDeployment::pinVolumes(): a volume gets this Node on its first mount, and a volume on
// another Node stops the deployment (decision 0007).
func pinVolumes(u *apiwrite.Unit, node *models.Node, workload *models.NodeWorkload, configuration *apiwrite.Map) error {
	list, _ := configuration.Get("volumes").([]any)
	if len(list) == 0 {
		return nil
	}
	if supported, _ := clusternode.Supports(node, "volume.mounts.v1"); !supported {
		return refuse("Server %s does not support volume.mounts.v1. Upgrade Sentinel and try again.", node.Name)
	}
	volumes := map[string]*models.NodeVolume{}
	for _, item := range list {
		mount, _ := item.(*apiwrite.Map)
		if mount == nil {
			continue
		}
		uuid := apiwrite.String(mount.Get("volume_uuid"))
		if _, seen := volumes[uuid]; seen {
			continue
		}
		volume, err := models.First[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND uuid=$2", workload.ID, uuid)
		if err != nil {
			return err
		}
		if volume == nil {
			volume, err = models.First[models.NodeVolume](u.Ctx, "id",
				"uuid=$2 AND id IN (SELECT node_volume_id FROM node_volume_mounts WHERE node_workload_id=$1)", workload.ID, uuid)
			if err != nil {
				return err
			}
		}
		volumes[uuid] = volume
	}
	for _, item := range list {
		mount, _ := item.(*apiwrite.Map)
		if mount == nil {
			continue
		}
		uuid := apiwrite.String(mount.Get("volume_uuid"))
		path := apiwrite.String(mount.Get("container_path"))
		normalized, ok := NormalizeMountPath(path)
		volume := volumes[uuid]
		if volume == nil || podmanName(volume) != apiwrite.String(mount.Get("volume_name")) || !ok || normalized != path {
			return refuse("The volume mounted at %s no longer exists. Deploy the resource again to use its current storage.", path)
		}
		if volume.NodeID == nil {
			if err := models.Update(u.Ctx, volume, apiwrite.M("node_id", node.ID)); err != nil {
				return err
			}
		} else if *volume.NodeID != node.ID {
			server, err := models.First[models.Node](u.Ctx, "", "id=$1", *volume.NodeID)
			if err != nil {
				return err
			}
			name := "another server"
			if server != nil {
				name = server.Name
			}
			return refuse("The volume %s is on server %s. Move the resource instead.", volume.Name, name)
		}
	}
	return nil
}

// ensureRevisionCapabilities is the capability check of DispatchWorkloadDeployment::prepare().
func ensureRevisionCapabilities(u *apiwrite.Unit, key *crypt.Encrypter, node *models.Node, workload *models.NodeWorkload, configuration *apiwrite.Map, revision *models.NodeWorkloadRevision) error {
	ensure := func(capability string) error {
		if supported, _ := clusternode.Supports(node, capability); !supported {
			return refuse("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, capability)
		}
		return nil
	}
	if list, _ := configuration.Get("volumes").([]any); len(list) > 0 {
		if err := ensure("volume.mounts.v1"); err != nil {
			return err
		}
	}
	if secrets, err := openMap(key, revision.Secrets); err != nil {
		return err
	} else if secrets.Len() > 0 {
		if err := ensure("workload.secrets.v1"); err != nil {
			return err
		}
		owner := false
		for _, name := range secrets.Keys() {
			if entry, ok := secrets.Get(name).(*apiwrite.Map); ok && entry != nil {
				owner = true
			}
		}
		if owner {
			if err := ensure("workload.secrets.owner.v1"); err != nil {
				return err
			}
		}
	}
	if health := healthCheckFromConfiguration(configuration); health != nil {
		if err := ensure("workload.healthcheck.v1"); err != nil {
			return err
		}
		if strings.HasPrefix(strings.TrimSpace(apiwrite.String(health.Get("command"))), "[") {
			if err := ensure("workload.healthcheck.exec.v1"); err != nil {
				return err
			}
		}
	}
	hasFiles := !apiwrite.Blank(configuration.Get("file_mounts")) || !apiwrite.Blank(configuration.Get("files"))
	if ca := child(configuration, "cluster_ca"); ca != nil && apiwrite.String(ca.Get("certificate")) != "" {
		hasFiles = true
	}
	if hasFiles {
		if err := ensure("workload.files.v1"); err != nil {
			return err
		}
	}
	// The requester had to be an admin for the options that need one, when the deployment was queued.
	if reason, err := noderuntime.EnsureRevision(u, node, configuration, nil, workload.TeamID, "This application"); err != nil || reason != "" {
		return orRefuse(err, reason)
	}
	options := child(configuration, "runtime_options")
	for _, need := range []struct {
		capability string
		needed     bool
	}{
		{protocol.CapabilityWorkloadContainerSocket, !apiwrite.Blank(configuration.Get("container_socket_paths"))},
		{protocol.CapabilityWorkloadUser, !apiwrite.Blank(configuration.Get("user"))},
		{protocol.CapabilityWorkloadRuntimeOptions, options.Len() > 0},
		// Without the search domain, the services of a stack cannot reach each other by their short names.
		{protocol.CapabilityWorkloadDNSSearch, workload.NodeStackID != nil},
	} {
		if need.needed {
			if err := ensure(need.capability); err != nil {
				return err
			}
		}
	}
	return nil
}

const (
	volumeMountPathError  = "Enter an absolute path inside the container, for example /data. It cannot be /, contain .., a comma, or a null byte."
	maxVolumesPerWorkload = 32
)

var volumeNamePattern = regexp.MustCompile(`^[\pL\pN ._-]+$`)

// ValidateVolumeName checks the name rules of CreateNodeVolume.
func ValidateVolumeName(name string) *apiwrite.Errors {
	errs := apiwrite.NewErrors()
	trimmed := strings.TrimSpace(name)
	switch {
	case trimmed == "":
		errs.Add("name", "The name field is required.")
	case len([]rune(trimmed)) > 255:
		errs.Add("name", "The name field must not be greater than 255 characters.")
	case !volumeNamePattern.MatchString(trimmed):
		errs.Add("name", "Use letters, numbers, spaces, dots, dashes, and underscores.")
	}
	return errs
}

func hasActiveMove(u *apiwrite.Unit, workload int64) (bool, error) {
	return models.Exists[models.NodeOperation](u.Ctx,
		"node_workload_id=$1 AND command_type='workload.move.v1' AND status IN ('queued','dispatched','running','verifying','uncertain')", workload)
}

// Mounted is a volume of a workload with its path in the containers of this workload.
type Mounted struct {
	*models.NodeVolume
	Path     string
	ReadOnly bool
}

// Shared tells whether the volume belongs to the stack, so other services can also mount it.
func (m Mounted) Shared() bool { return m.NodeStackID != nil }

// MountedVolumes gives the own volumes of a workload, also the detached ones, and the volumes of its stack that it mounts.
func MountedVolumes(u *apiwrite.Unit, workload *models.NodeWorkload) ([]Mounted, error) {
	own, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1", workload.ID)
	if err != nil {
		return nil, err
	}
	list := make([]Mounted, 0, len(own))
	for _, volume := range own {
		list = append(list, Mounted{NodeVolume: volume, Path: text(volume.MountPath)})
	}
	mounts, err := models.List[models.NodeVolumeMount](u.Ctx, "id", "node_workload_id=$1", workload.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(mounts))
	for i, mount := range mounts {
		ids[i] = mount.NodeVolumeID
	}
	shared, err := models.Related[models.NodeVolume](u.Ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, mount := range mounts {
		if volume := shared[mount.NodeVolumeID]; volume != nil {
			list = append(list, Mounted{volume, mount.MountPath, mount.ReadOnly})
		}
	}
	slices.SortStableFunc(list, func(a, b Mounted) int { return strings.Compare(a.Path, b.Path) })
	return list, nil
}

// FindVolume finds a volume that is in MountedVolumes by UUID.
func FindVolume(u *apiwrite.Unit, workload *models.NodeWorkload, uuid string) (*Mounted, error) {
	list, err := MountedVolumes(u, workload)
	if err != nil {
		return nil, err
	}
	for _, volume := range list {
		if volume.UUID == uuid && volume.TeamID == workload.TeamID {
			return &volume, nil
		}
	}
	return nil, nil
}

// Replicas is the number of placements of a workload.
func Replicas(ctx context.Context, workload int64) (int, error) {
	placements, err := models.Select[int64](ctx, "SELECT instance FROM node_workload_nodes WHERE node_workload_id=$1", workload)
	return len(placements), err
}

// ValidateNewVolume runs the checks of CreateVolume without the write, and returns the normalized mount path.
func ValidateNewVolume(u *apiwrite.Unit, workloadID int64, name, mountPath string) (string, error) {
	_, path, err := validateNewVolume(u, workloadID, name, mountPath)
	return path, err
}

func validateNewVolume(u *apiwrite.Unit, workloadID int64, name, mountPath string) (*models.NodeWorkload, string, error) {
	if errs := ValidateVolumeName(name); errs.Any() {
		return nil, "", &Invalid{errs}
	}
	path, ok := NormalizeMountPath(mountPath)
	if !ok {
		return nil, "", invalid("mount_path", volumeMountPathError)
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return nil, "", err
	}
	replicas, err := Replicas(u.Ctx, workload.ID)
	if err != nil {
		return nil, "", err
	}
	if replicas > 1 || workload.Replicas > 1 {
		return nil, "", invalid("mount_path", "This resource runs more than one replica. A volume lives on one server and has one writer, so set the replicas to 1 first.")
	}
	if active, err := hasActiveMove(u, workload.ID); err != nil {
		return nil, "", err
	} else if active {
		return nil, "", invalid("mount_path", "Wait until the move of this resource finishes.")
	}
	volumes, err := MountedVolumes(u, workload)
	if err != nil {
		return nil, "", err
	}
	active := []Mounted{}
	for _, volume := range volumes {
		if volume.DetachedAt == nil {
			active = append(active, volume)
		}
	}
	if len(active) >= maxVolumesPerWorkload {
		return nil, "", invalid("mount_path", fmt.Sprintf("A resource can have at most %d volumes.", maxVolumesPerWorkload))
	}
	for _, volume := range active {
		if volume.Path == path {
			return nil, "", invalid("mount_path", "Another volume is already mounted at "+path+".")
		}
	}
	return workload, path, nil
}

// CreateVolume is CreateNodeVolume::handle().
func CreateVolume(u *apiwrite.Unit, workloadID int64, name, mountPath string) (*models.NodeVolume, error) {
	workload, path, err := validateNewVolume(u, workloadID, name, mountPath)
	if err != nil {
		return nil, err
	}
	return models.Create[models.NodeVolume](u.Ctx, apiwrite.M("team_id", workload.TeamID, "node_workload_id", workload.ID,
		"name", strings.TrimSpace(name), "mount_path", path))
}

// latestRevisionMounts tells whether the latest revision of a workload mounts a volume.
func latestRevisionMounts(u *apiwrite.Unit, workloadID int64, volumeUUID string) (bool, error) {
	latest, err := latestRevision(u.Ctx, workloadID)
	if err != nil || latest == nil {
		return false, err
	}
	configuration, err := openMap(u.Crypt, &latest.Configuration)
	if err != nil {
		return false, err
	}
	list, _ := configuration.Get("volumes").([]any)
	for _, item := range list {
		if mount, ok := item.(*apiwrite.Map); ok && mount != nil && apiwrite.String(mount.Get("volume_uuid")) == volumeUUID {
			return true, nil
		}
	}
	return false, nil
}

// RemoveVolume removes a volume from a workload. The next deployment does not mount it. A volume of the stack stays for the other services.
func RemoveVolume(u *apiwrite.Unit, workloadID int64, volumeUUID string) (string, error) {
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return "", err
	}
	found, err := FindVolume(u, workload, volumeUUID)
	if err != nil || found == nil {
		return "", err
	}
	volume, err := models.Lock[models.NodeVolume](u.Ctx, found.ID)
	if err != nil || volume == nil {
		return "", err
	}
	if active, err := hasActiveMove(u, workload.ID); err != nil {
		return "", err
	} else if active {
		return "", refuse("Wait until the move of this resource finishes.")
	}
	if found.Shared() {
		_, err := models.DeleteWhere[models.NodeVolumeMount](u.Ctx, "node_volume_id=$1 AND node_workload_id=$2", volume.ID, workload.ID)
		return "detached", err
	}
	if volume.NodeID == nil {
		mounted, err := latestRevisionMounts(u, workload.ID, volume.UUID)
		if err != nil {
			return "", err
		}
		if !mounted {
			return "deleted", models.Delete(u.Ctx, volume)
		}
	}
	if volume.DetachedAt == nil {
		now := u.Now()
		if err := models.Update(u.Ctx, volume, apiwrite.M("detached_at", now)); err != nil {
			return "", err
		}
	}
	return "detached", nil
}

// UpdateVolume renames a volume or changes its path in this workload.
func UpdateVolume(u *apiwrite.Unit, workloadID int64, volumeUUID string, name, mountPath *string) (*Mounted, error) {
	if name != nil {
		if errs := ValidateVolumeName(*name); errs.Any() {
			return nil, &Invalid{errs}
		}
	}
	var path string
	if mountPath != nil {
		var ok bool
		path, ok = NormalizeMountPath(*mountPath)
		if !ok {
			return nil, invalid("mount_path", volumeMountPathError)
		}
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return nil, err
	}
	list, err := MountedVolumes(u, workload)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(list, func(m Mounted) bool { return m.UUID == volumeUUID })
	if at < 0 {
		return nil, nil
	}
	found := list[at]
	volume, err := models.Lock[models.NodeVolume](u.Ctx, found.ID)
	if err != nil || volume == nil {
		return nil, err
	}
	if active, err := hasActiveMove(u, workload.ID); err != nil {
		return nil, err
	} else if active {
		return nil, invalid("mount_path", "Wait until the move of this resource finishes.")
	}
	if volume.DetachedAt != nil {
		return nil, invalid("volume", "This resource does not mount the volume.")
	}
	if mountPath != nil {
		for _, other := range list {
			if other.ID != volume.ID && other.DetachedAt == nil && other.Path == path {
				return nil, invalid("mount_path", "Another volume is already mounted at "+path+".")
			}
		}
	}
	if name != nil {
		if err := models.Update(u.Ctx, volume, apiwrite.M("name", strings.TrimSpace(*name))); err != nil {
			return nil, err
		}
	}
	if mountPath != nil {
		if found.Shared() {
			mount, err := models.First[models.NodeVolumeMount](u.Ctx, "", "node_volume_id=$1 AND node_workload_id=$2", volume.ID, workload.ID)
			if err != nil || mount == nil {
				return nil, err
			}
			err = models.Update(u.Ctx, mount, apiwrite.M("mount_path", path))
			if err != nil {
				return nil, err
			}
		} else if err := models.Update(u.Ctx, volume, apiwrite.M("mount_path", path)); err != nil {
			return nil, err
		}
	}
	return FindVolume(u, workload, volumeUUID)
}

func podmanName(volume *models.NodeVolume) string { return "coolify-vol-" + volume.UUID }

// copyName is the volume that has the data of a copy. A copy has its own name on the Node of the volume.
func copyName(volume *models.NodeVolume, copy *models.NodeVolumeCopy) string {
	if name := text(copy.PodmanName); name != "" {
		return name
	}
	return podmanName(volume)
}

// deleteNodeVolumes deletes volumes with their data on a Node. A volume that is gone already is no error, so a retry after a
// partial failure succeeds. Every error is a *Refusal.
func deleteNodeVolumes(ctx context.Context, link nodelink.Link, node *models.Node, names ...string) error {
	if supported, _ := clusternode.Supports(node, protocol.CapabilityVolumeDelete); !supported {
		return refuse("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, protocol.CapabilityVolumeDelete)
	}
	result, err := nodelink.Send(ctx, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityVolumeDelete,
		Payload:     &controlv1.Command_VolumeDelete{VolumeDelete: &controlv1.VolumeDeleteRequest{Names: names}},
	})
	switch {
	case err != nil && strings.Contains(err.Error(), "is used by the container"):
		return refuse("Redeploy first. A container on %s still uses this volume.", node.Name)
	case err != nil:
		return refuse("%s", err.Error())
	case result.GetVolumeDelete() == nil:
		return refuse("Sentinel sent no usable volume deletion result.")
	}
	return nil
}

// DeleteVolumeData deletes the data of a detached volume and its copies, then the record.
func DeleteVolumeData(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workloadID int64, volumeUUID string) (*models.NodeVolume, error) {
	return deleteVolumeData(ctx, s, link, func(u *apiwrite.Unit) (*models.NodeVolume, []int64, error) {
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || workload == nil {
			return nil, nil, err
		}
		volume, err := models.First[models.NodeVolume](u.Ctx, "", "node_workload_id=$1 AND uuid=$2", workload.ID, volumeUUID)
		if err == nil && volume != nil && volume.DetachedAt == nil {
			err = refuse("Remove the volume from the resource first.")
		}
		return volume, []int64{workload.ID}, err
	})
}

// DeleteStackVolumeData deletes the data of a volume of a stack when no service mounts it. The result is nil when the stack does not have it.
func DeleteStackVolumeData(ctx context.Context, s *apiwrite.Service, link nodelink.Link, stackID int64, volumeUUID string) (*models.NodeVolume, error) {
	return deleteVolumeData(ctx, s, link, func(u *apiwrite.Unit) (*models.NodeVolume, []int64, error) {
		stack, err := models.Lock[models.NodeStack](u.Ctx, stackID)
		if err != nil || stack == nil {
			return nil, nil, err
		}
		volume, err := models.First[models.NodeVolume](u.Ctx, "", "node_stack_id=$1 AND uuid=$2", stack.ID, volumeUUID)
		if err != nil || volume == nil {
			return nil, nil, err
		}
		services, err := models.Pluck[models.NodeWorkload, int64](u.Ctx, "id", "id", "node_stack_id=$1", stack.ID)
		if err != nil {
			return nil, nil, err
		}
		names, err := models.Pluck[models.NodeWorkload, string](u.Ctx, "stack_service", "id",
			"stack_service IS NOT NULL AND id IN (SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$1)", volume.ID)
		if err != nil {
			return nil, nil, err
		}
		if len(names) > 0 {
			return nil, nil, refuse("These services still mount this volume: %s. Remove it from them first.", strings.Join(names, ", "))
		}
		return volume, services, nil
	})
}

// deleteVolumeData asks find for the volume and the workloads that can use it. The send happens outside any database transaction.
func deleteVolumeData(ctx context.Context, s *apiwrite.Service, link nodelink.Link, find func(*apiwrite.Unit) (*models.NodeVolume, []int64, error)) (*models.NodeVolume, error) {
	var volume *models.NodeVolume
	var node *models.Node
	var copies []*models.NodeVolumeCopy
	var copyNodes map[int64]*models.Node
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, workloads, err := find(u)
		if err != nil || found == nil {
			return err
		}
		if volume, err = models.Lock[models.NodeVolume](u.Ctx, found.ID); err != nil || volume == nil {
			return err
		}
		for _, workload := range workloads {
			if active, err := hasActiveMove(u, workload); err != nil {
				return err
			} else if active {
				return refuse("Wait until the move of this resource finishes.")
			}
			if mounted, err := latestRevisionMounts(u, workload, volume.UUID); err != nil {
				return err
			} else if mounted {
				return refuse("Redeploy first. The current configuration of the resource still mounts this volume.")
			}
		}
		if backups, err := models.Exists[models.ScheduledVolumeBackup](u.Ctx, "backupable_type=$1 AND backupable_id=$2", `App\Models\NodeVolume`, volume.ID); err != nil {
			return err
		} else if backups {
			return refuse("Delete the backup schedule of this volume and its archives first.")
		}
		if volume.NodeID != nil {
			node, err = models.First[models.Node](u.Ctx, "", "id=$1", *volume.NodeID)
			if err != nil {
				return err
			}
		}
		copies, err = models.List[models.NodeVolumeCopy](u.Ctx, "id", "node_volume_id=$1", volume.ID)
		if err != nil {
			return err
		}
		copyNodes = map[int64]*models.Node{}
		for _, copy := range copies {
			copyNode, err := models.First[models.Node](u.Ctx, "", "id=$1", copy.NodeID)
			if err != nil {
				return err
			}
			if copyNode != nil {
				copyNodes[copy.NodeID] = copyNode
			}
		}
		return nil
	})
	if err != nil || volume == nil {
		return nil, err
	}
	for _, copy := range copies {
		owner, name := copyNodes[copy.NodeID], copyName(volume, copy)
		if owner == nil || volume.NodeID != nil && *volume.NodeID == copy.NodeID && name == podmanName(volume) {
			continue
		}
		if err := deleteNodeVolumes(ctx, link, owner, name); err != nil {
			return nil, err
		}
	}
	if node != nil {
		if err := deleteNodeVolumes(ctx, link, node, podmanName(volume)); err != nil {
			return nil, err
		}
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, copy := range copies {
			if _, err := models.DeleteWhere[models.NodeVolumeCopy](u.Ctx, "id=$1", copy.ID); err != nil {
				return err
			}
		}
		_, err := models.DeleteWhere[models.NodeVolume](u.Ctx, "id=$1", volume.ID)
		return err
	})
	return volume, err
}

// VolumeInventoryStatus is NodeVolume::inventoryStatus().
func VolumeInventoryStatus(volume *models.NodeVolume, node *models.Node, now time.Time) string {
	if volume.NodeID == nil {
		return "not created"
	}
	if node == nil || node.VolumeInventory == nil {
		return "unknown"
	}
	metadata := clusternode.Metadata(node)
	observed, ok := phptime.Parse(apiwrite.String(metadata.Get("container_inventory_observed_at")))
	if !ok || !observed.After(now.Add(-5*time.Minute)) {
		return "unknown"
	}
	list, _ := node.VolumeInventory.Decode().([]any)
	for _, item := range list {
		if apiwrite.String(item) == podmanName(volume) {
			return "ready"
		}
	}
	return "missing"
}

// FilesSupported tells whether every Node of the clusters of a workload supports file mounts.
func FilesSupported(u *apiwrite.Unit, workloadID int64) (bool, error) {
	nodes, err := models.Select[models.Node](u.Ctx, `SELECT n.* FROM nodes n WHERE n.node_cluster_id IN (
 SELECT n2.node_cluster_id FROM node_workload_nodes p JOIN nodes n2 ON n2.id=p.node_id
 WHERE p.node_workload_id=$1 AND n2.node_cluster_id IS NOT NULL)`, workloadID)
	if err != nil || len(nodes) == 0 {
		return false, err
	}
	for _, node := range nodes {
		if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadFiles); !supported {
			return false, nil
		}
	}
	return true, nil
}

// DeleteVolumeCopy deletes the data of a retained copy on its Node, then the record. It is false for a copy that does not exist.
func DeleteVolumeCopy(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workloadID int64, copyUUID string) (bool, error) {
	type found struct {
		copy   *models.NodeVolumeCopy
		volume *models.NodeVolume
		node   *models.Node
	}
	var item *found
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || workload == nil {
			return err
		}
		copy, err := models.First[models.NodeVolumeCopy](u.Ctx, "",
			`uuid=$1 AND state='retained' AND node_volume_id IN (SELECT id FROM node_volumes WHERE node_workload_id=$2
 OR id IN (SELECT node_volume_id FROM node_volume_mounts WHERE node_workload_id=$2))`, copyUUID, workload.ID)
		if err != nil || copy == nil {
			return err
		}
		volume, err := models.Lock[models.NodeVolume](u.Ctx, copy.NodeVolumeID)
		if err != nil || volume == nil || volume.TeamID != workload.TeamID {
			return err
		}
		if copy, err = models.Lock[models.NodeVolumeCopy](u.Ctx, copy.ID); err != nil || copy == nil {
			return err
		}
		if active, err := hasActiveMove(u, workload.ID); err != nil {
			return err
		} else if active {
			return refuse("Wait until the move of this application finishes.")
		}
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", copy.NodeID)
		if err != nil {
			return err
		}
		item = &found{copy: copy, volume: volume, node: node}
		return nil
	})
	if err != nil || item == nil {
		return false, err
	}
	name := copyName(item.volume, item.copy)
	live := item.volume.NodeID != nil && *item.volume.NodeID == item.copy.NodeID && name == podmanName(item.volume)
	if !live && item.node != nil {
		if err := deleteNodeVolumes(ctx, link, item.node, name); err != nil {
			return false, err
		}
	}
	return true, s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := models.DeleteWhere[models.NodeVolumeCopy](u.Ctx, "id=$1", item.copy.ID)
		return err
	})
}

// The owners of a volume: columns of node_volumes.
const (
	ofWorkload = "node_workload_id"
	ofStack    = "node_stack_id"
)

// DeleteStackVolumes deletes the backup schedules of the volumes that the services of a stack shared and, with data, also their archives
// and their data on each server. Call it after the services are gone.
func DeleteStackVolumes(ctx context.Context, s *apiwrite.Service, link nodelink.Link, stack *models.NodeStack, data bool) error {
	if data {
		if err := deleteVolumes(ctx, s, link, ofStack, stack.ID, stack.TeamID, "The shared volumes of the deleted stack '"+stack.Name+"'"); err != nil {
			return err
		}
	}
	return deleteBackupSchedules(ctx, s, ofStack, stack.ID, data)
}

// deleteVolumes removes the data of the volumes and copies of a deleted resource from their Nodes. subject starts the text for the team when
// a server keeps one.
func deleteVolumes(ctx context.Context, s *apiwrite.Service, link nodelink.Link, owner string, id, teamID int64, subject string) error {
	type group struct {
		node  *models.Node
		names []string
	}
	groups := map[int64]*group{}
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		volumes, err := models.List[models.NodeVolume](u.Ctx, "id", owner+"=$1", id)
		if err != nil {
			return err
		}
		add := func(nodeID int64, volumeName string) error {
			if _, exists := groups[nodeID]; exists {
				groups[nodeID].names = append(groups[nodeID].names, volumeName)
				return nil
			}
			node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
			if err != nil || node == nil {
				return err
			}
			groups[nodeID] = &group{node: node, names: []string{volumeName}}
			return nil
		}
		for _, volume := range volumes {
			if volume.NodeID != nil {
				if err := add(*volume.NodeID, podmanName(volume)); err != nil {
					return err
				}
			}
			copies, err := models.List[models.NodeVolumeCopy](u.Ctx, "id", "node_volume_id=$1", volume.ID)
			if err != nil {
				return err
			}
			for _, copy := range copies {
				if err := add(copy.NodeID, copyName(volume, copy)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var failures []string
	for _, g := range groups {
		slices.Sort(g.names)
		if err := deleteNodeVolumes(ctx, link, g.node, slices.Compact(g.names)...); err != nil {
			failures = append(failures, g.node.Name+": "+err.Error())
		}
	}
	if len(failures) == 0 {
		return nil
	}
	message := subject + " could not be deleted on every server. They remain as orphan volumes on the server page. Error: " + strings.Join(failures, " ")
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		u.Dispatch(handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", teamID), "success": false, "message": message,
		}})
		return nil
	})
}
