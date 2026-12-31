package clusterapplications

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
)

const (
	volumeMountPathError = "Enter an absolute path inside the container, for example /data. It cannot be /, contain .., a comma, or a null byte."
	volumeGitRefusal     = "This stack reads its Compose file from Git at each deploy. Change the volumes in the file in the repository."
	volumeGitPathRefusal = "This stack reads its Compose file from Git at each deploy. Change the mount path in the file in the repository."
)

func volumeInvalid(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &workload.Invalid{Errors: errs}
}

// volumeStack is the stack of a service, or nil for an application or a database.
func volumeStack(c *apiwrite.Call, w *models.NodeWorkload) (*models.NodeStack, error) {
	if w.NodeStackID == nil || w.StackService == nil {
		return nil, nil
	}
	stack, err := models.FirstOwned[models.NodeStack](c.Ctx, c.P.TeamID, "", "id=$2", *w.NodeStackID)
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return nil, errNoStack
	}
	return stack, nil
}

// volumeEditStack saves a new Compose file of a stack after the transaction of the request commits.
func volumeEditStack(c *apiwrite.Call, stack *models.NodeStack, source string) error {
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return err
	}
	_, err := nodestack.Edit(c.Ctx, c.Acting(), stack.ID, source, stackUser(c))
	return actionError(err)
}

func volumeMountedAt(c *apiwrite.Call, w *models.NodeWorkload, path string) (*workload.Mounted, error) {
	list, err := workload.MountedVolumes(c.Unit, w)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Path == path && list[i].DetachedAt == nil {
			return &list[i], nil
		}
	}
	return nil, apiwrite.NotFound("Volume")
}

func volumeRow(c *apiwrite.Call, volume workload.Mounted) (*apiwrite.Map, error) {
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
	return apiwrite.M(
		"uuid", volume.UUID, "name", volume.Name, "mount_path", volume.Path, "read_only", volume.ReadOnly,
		"shared", volume.Shared(), "detached", volume.DetachedAt != nil,
		"server_uuid", serverUUID, "server_name", serverName,
		"status", workload.VolumeInventoryStatus(volume.NodeVolume, node, c.Unit.Now()), "backup_schedule_uuid", backup,
	), nil
}

// Volumes lists the volumes of a cluster application or of a service of a stack. Without a service, it lists the ones that services share.
func Volumes(c *apiwrite.Call) (*apiwrite.Response, error) {
	if stack, err := wholeStack(c, clusternode.Read); err != nil {
		return nil, err
	} else if stack != nil {
		return sharedVolumes(c, stack)
	}
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	list, err := workload.MountedVolumes(c.Unit, found)
	if err != nil {
		return nil, err
	}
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
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := settings(c)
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
	stack, err := volumeStack(c, found)
	if err != nil {
		return nil, err
	}
	if stack != nil {
		if nodestack.HasGit(stack) {
			return nil, actionError(&workload.Refusal{Message: volumeGitRefusal})
		}
		path, err := workload.ValidateNewVolume(c.Unit, found.ID, in.Text("name"), in.Text("mount_path"))
		if err != nil {
			return nil, actionError(err)
		}
		file, err := nodestack.ParseCompose(stack.ComposeRaw, *found.StackService)
		if err != nil {
			return nil, actionError(err)
		}
		if err := file.AddVolume(in.Text("name"), path); err != nil {
			return nil, actionError(err)
		}
		if err := volumeEditStack(c, stack, file.Dump()); err != nil {
			return nil, err
		}
		volume, err := volumeMountedAt(c, found, path)
		if err != nil {
			return nil, err
		}
		row, err := volumeRow(c, *volume)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, row)
	}
	volume, err := workload.CreateVolume(c.Unit, found.ID, in.Text("name"), in.Text("mount_path"))
	if err != nil {
		return nil, actionError(err)
	}
	row, err := volumeRow(c, workload.Mounted{NodeVolume: volume, Path: *volume.MountPath})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateVolume renames a volume or changes its mount path.
func UpdateVolume(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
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
	in, err := settings(c)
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
	if name != nil {
		if errs := workload.ValidateVolumeName(*name); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
	}
	stack, err := volumeStack(c, found)
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return volumeUpdateResponse(c, found, volume, name, mountPath)
	}
	if mountPath == nil {
		return volumeUpdateResponse(c, found, volume, name, nil)
	}
	path, ok := workload.NormalizeMountPath(*mountPath)
	if !ok {
		return nil, actionError(volumeInvalid("mount_path", volumeMountPathError))
	}
	if path == volume.Path {
		return volumeUpdateResponse(c, found, volume, name, mountPath)
	}
	if nodestack.HasGit(stack) {
		if volume.Shared() {
			return nil, actionError(&workload.Refusal{Message: volumeGitPathRefusal})
		}
		return volumeUpdateResponse(c, found, volume, name, mountPath)
	}
	file, err := nodestack.ParseCompose(stack.ComposeRaw, *found.StackService)
	if err != nil {
		return nil, actionError(err)
	}
	if err := file.MoveVolume(volume.Path, path); err != nil {
		return nil, actionError(err)
	}
	if volume.Shared() {
		// The Compose file moves the mount. The row keeps the path until Edit runs.
		if _, err := workload.UpdateVolume(c.Unit, found.ID, volume.UUID, name, nil); err != nil {
			return nil, actionError(err)
		}
		list, err := workload.MountedVolumes(c.Unit, found)
		if err != nil {
			return nil, err
		}
		for _, other := range list {
			if other.ID != volume.ID && other.DetachedAt == nil && other.Path == path {
				return nil, actionError(volumeInvalid("mount_path", "Another volume is already mounted at "+path+"."))
			}
		}
		if err := volumeEditStack(c, stack, file.Dump()); err != nil {
			return nil, err
		}
		updated, err := workload.FindVolume(c.Unit, found, volume.UUID)
		if err != nil {
			return nil, err
		}
		if updated == nil {
			return nil, apiwrite.FailMessage(404, "Volume not found.")
		}
		row, err := volumeRow(c, *updated)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, row)
	}
	// An own volume changes its row first, so that Edit finds it at the new path and creates no second volume.
	previous := volume.Path
	if _, err := workload.UpdateVolume(c.Unit, found.ID, volume.UUID, name, mountPath); err != nil {
		return nil, actionError(err)
	}
	if err := volumeEditStack(c, stack, file.Dump()); err != nil {
		// The file still has the old path, so the volume keeps it too.
		return nil, errors.Join(err, c.Acting().InTx(c.Ctx, func(u *apiwrite.Unit) error {
			_, err := workload.UpdateVolume(u, found.ID, volume.UUID, nil, &previous)
			return err
		}))
	}
	updated, err := workload.FindVolume(c.Unit, found, volume.UUID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, apiwrite.FailMessage(404, "Volume not found.")
	}
	row, err := volumeRow(c, *updated)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// volumeUpdateResponse changes only the row of a volume, without a Compose file edit.
func volumeUpdateResponse(c *apiwrite.Call, found *models.NodeWorkload, volume *workload.Mounted, name, mountPath *string) (*apiwrite.Response, error) {
	_, err := workload.UpdateVolume(c.Unit, found.ID, volume.UUID, name, mountPath)
	if err != nil {
		return nil, actionError(err)
	}
	updated, err := workload.FindVolume(c.Unit, found, volume.UUID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, apiwrite.FailMessage(404, "Volume not found.")
	}
	row, err := volumeRow(c, *updated)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// DeleteVolume removes a volume from a cluster application, and its data with delete_data.
func DeleteVolume(c *apiwrite.Call) (*apiwrite.Response, error) {
	if stack, err := wholeStack(c, clusternode.Delete); err != nil {
		return nil, err
	} else if stack != nil {
		return deleteSharedVolume(c, stack)
	}
	found, err := find(c, clusternode.Write)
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
	in, err := settings(c)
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
	stack, err := volumeStack(c, found)
	if err != nil {
		return nil, err
	}
	if stack != nil && !nodestack.HasGit(stack) {
		file, err := nodestack.ParseCompose(stack.ComposeRaw, *found.StackService)
		if err != nil {
			return nil, actionError(err)
		}
		if file.RemoveVolume(volume.Path) {
			if err := volumeEditStack(c, stack, file.Dump()); err != nil {
				return nil, err
			}
		}
	}
	outcome, err := workload.RemoveVolume(c.Unit, found.ID, volume.UUID)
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
	if volume.Shared() {
		_, err = workload.DeleteStackVolumeData(c.Ctx, c.Acting(), clusternode.Link(), *volume.NodeStackID, volume.UUID)
	} else {
		_, err = workload.DeleteVolumeData(c.Ctx, c.Acting(), clusternode.Link(), found.ID, volume.UUID)
	}
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return apiwrite.JSON(400, apiwrite.M("message", "Volume removed from the configuration, but its data stays: "+refusal.Message))
	} else if err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Volume and its data deleted.")
}
