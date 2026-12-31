package clusterapplications

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

func volumeRow(c *apiwrite.Call, volume *models.NodeVolume) (*apiwrite.Map, error) {
	var node *models.Node
	if volume.NodeID != nil {
		var err error
		if node, err = models.First[models.Node](c.Ctx, "", "id=$1", *volume.NodeID); err != nil {
			return nil, err
		}
	}
	var backup any
	schedule, err := models.First[models.ScheduledVolumeBackup](c.Ctx, "id",
		"backupable_type=$1 AND backupable_id=$2", `App\Models\NodeVolume`, volume.ID)
	if err != nil {
		return nil, err
	}
	if schedule != nil {
		backup = schedule.UUID
	}
	var serverUUID, serverName any
	if node != nil {
		serverUUID, serverName = node.UUID, node.Name
	}
	var mountPath any
	if volume.MountPath != nil {
		mountPath = *volume.MountPath
	}
	return apiwrite.M(
		"uuid", volume.UUID, "name", volume.Name, "mount_path", mountPath, "read_only", false,
		"shared", volume.NodeStackID != nil, "detached", volume.DetachedAt != nil,
		"server_uuid", serverUUID, "server_name", serverName,
		"status", workload.VolumeInventoryStatus(volume, node, c.Unit.Now()), "backup_schedule_uuid", backup,
	), nil
}

// Volumes lists the volumes of a cluster application.
func Volumes(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read, isApplication)
	if err != nil {
		return nil, err
	}
	list, err := models.List[models.NodeVolume](c.Ctx, "id", "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b *models.NodeVolume) int {
		ap, bp := "", ""
		if a.MountPath != nil {
			ap = *a.MountPath
		}
		if b.MountPath != nil {
			bp = *b.MountPath
		}
		return strings.Compare(ap, bp)
	})
	result := []any{}
	for _, volume := range list {
		row, err := volumeRow(c, volume)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return apiwrite.JSON(200, result)
}

// CreateVolume adds a volume to a cluster application.
func CreateVolume(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	for _, key := range in.Keys() {
		if key != "name" && key != "mount_path" {
			errs := apiwrite.NewErrors()
			errs.Add(key, "This field is not allowed.")
			return nil, apiwrite.Invalid(errs)
		}
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("name", "required|string"), apiwrite.F("mount_path", "required|string|max:4096")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	volume, err := workload.CreateVolume(c.Unit, found.ID, in.Text("name"), in.Text("mount_path"))
	if err != nil {
		return nil, actionError(err)
	}
	row, err := volumeRow(c, volume)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateVolume renames a volume or changes its mount path.
func UpdateVolume(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	volume, err := workload.FindVolume(c.Unit, found, c.Param("volume_uuid"))
	if err != nil {
		return nil, err
	}
	if volume == nil {
		return nil, apiwrite.FailMessage(404, "Volume not found.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	for _, key := range in.Keys() {
		if key != "name" && key != "mount_path" {
			errs := apiwrite.NewErrors()
			errs.Add(key, "This field is not allowed.")
			return nil, apiwrite.Invalid(errs)
		}
	}
	if !in.Has("name") && !in.Has("mount_path") {
		return nil, apiwrite.FailMessage(422, "At least one field must be provided.")
	}
	if in.Has("name") && in.Text("name") == "" {
		errs := apiwrite.NewErrors()
		errs.Add("name", "The name field is required.")
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("mount_path") && strings.TrimSpace(in.Text("mount_path")) == "" {
		errs := apiwrite.NewErrors()
		errs.Add("mount_path", "The mount path field is required.")
		return nil, apiwrite.Invalid(errs)
	}
	var name, mountPath *string
	if in.Has("name") {
		value := in.Text("name")
		name = &value
	}
	if in.Has("mount_path") {
		value := in.Text("mount_path")
		mountPath = &value
	}
	updated, err := workload.UpdateVolume(c.Unit, found.ID, volume.UUID, name, mountPath)
	if err != nil {
		return nil, actionError(err)
	}
	row, err := volumeRow(c, updated)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// DeleteVolume removes a volume from a cluster application, and its data with delete_data.
func DeleteVolume(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	volume, err := workload.FindVolume(c.Unit, found, c.Param("volume_uuid"))
	if err != nil {
		return nil, err
	}
	if volume == nil {
		return nil, apiwrite.FailMessage(404, "Volume not found.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	deleteData := in.Boolean("delete_data", false)
	if deleteData {
		allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Delete, found.ID)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, apiwrite.Denied("")
		}
	}
	uuid := volume.UUID
	outcome, err := workload.RemoveVolume(c.Unit, found.ID, uuid)
	if err != nil {
		return nil, actionError(err)
	}
	if outcome == "deleted" {
		return apiwrite.Message(200, "Volume removed.")
	}
	if !deleteData {
		return apiwrite.Message(200, "Volume removed from the configuration. Redeploy to unmount it. Its data stays until you delete it.")
	}
	// The detached volume is saved before the Node deletes its data.
	if err := c.Commit(); err != nil {
		return nil, err
	}
	_, err = workload.DeleteVolumeData(c.Ctx, c.Acting(), clusternode.Link(), found.ID, uuid)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return apiwrite.JSON(400, apiwrite.M("message", "Volume removed from the configuration, but its data stays: "+refusal.Message))
	} else if err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Volume and its data deleted.")
}
