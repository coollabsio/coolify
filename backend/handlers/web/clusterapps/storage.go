package clusterapps

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodestack"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

func backupURL(p *page, backupUUID string) string {
	return "/project/" + url.PathEscape(p.project.UUID) + "/environment/" + url.PathEscape(p.environment.UUID) +
		"/cluster-application/" + url.PathEscape(p.workload.UUID) + "/backups/" + url.PathEscape(backupUUID)
}

func (p *page) storage() (inertia.Props, error) {
	now := p.unit.Now()
	volumes, err := workload.MountedVolumes(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	nodeIDs, volumeIDs := []int64{}, []int64{}
	for _, volume := range volumes {
		volumeIDs = append(volumeIDs, volume.ID)
		if volume.NodeID != nil {
			nodeIDs = append(nodeIDs, *volume.NodeID)
		}
	}
	copies, err := models.List[models.NodeVolumeCopy](p.unit.Ctx, "id", "node_volume_id=ANY($1)", volumeIDs)
	if err != nil {
		return nil, err
	}
	copiesByVolume := map[int64][]*models.NodeVolumeCopy{}
	for _, copy := range copies {
		copiesByVolume[copy.NodeVolumeID] = append(copiesByVolume[copy.NodeVolumeID], copy)
		nodeIDs = append(nodeIDs, copy.NodeID)
	}
	nodes, err := models.Related[models.Node](p.unit.Ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	backupSchedules, err := models.List[models.ScheduledVolumeBackup](p.unit.Ctx, "id",
		"backupable_type=$1 AND enabled AND backupable_id=ANY($2)", `App\Models\NodeVolume`, volumeIDs)
	if err != nil {
		return nil, err
	}
	backups := map[int64]string{}
	for _, schedule := range backupSchedules {
		if _, exists := backups[schedule.BackupableID]; !exists {
			backups[schedule.BackupableID] = schedule.UUID
		}
	}
	volumeRows := []inertia.Props{}
	retained := []inertia.Props{}
	for _, volume := range volumes {
		var node *models.Node
		if volume.NodeID != nil {
			node = nodes[*volume.NodeID]
		}
		backup := any(nil)
		if uuid, ok := backups[volume.ID]; ok {
			backup = backupURL(p, uuid)
		}
		server := any(nil)
		if node != nil {
			server = node.Name
		}
		receiving := false
		for _, copy := range copiesByVolume[volume.ID] {
			if copy.State == "receiving" {
				receiving = true
			}
			if copy.State == "retained" {
				copyServer := any(nil)
				if node := nodes[copy.NodeID]; node != nil {
					copyServer = node.Name
				}
				var deleteAfter any
				if copy.DeleteAfter != nil {
					deleteAfter = inertia.P("title", phptime.ISO(*copy.DeleteAfter), "text", phptime.Ago(*copy.DeleteAfter, now))
				}
				retained = append(retained, inertia.P("uuid", copy.UUID, "volume", volume.Name, "mountPath", volume.Path,
					"server", copyServer, "deleteAfter", deleteAfter))
			}
		}
		var sharedWith any
		if volume.Shared() {
			others, err := models.Pluck[models.NodeWorkload, string](p.unit.Ctx, "stack_service", "id",
				"stack_service IS NOT NULL AND id<>$1 AND id IN (SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$2)", p.workload.ID, volume.ID)
			if err != nil {
				return nil, err
			}
			sharedWith = append([]string{}, others...)
		}
		status := workload.VolumeInventoryStatus(volume.NodeVolume, node, now)
		volumeRows = append(volumeRows, inertia.P("uuid", volume.UUID, "backupUrl", backup, "name", volume.Name,
			"mountPath", volume.Path, "server", server, "detached", volume.DetachedAt != nil, "status", status,
			"receiving", receiving, "readOnly", volume.ReadOnly, "sharedWith", sharedWith))
	}
	replicas, err := workload.Replicas(p.unit.Ctx, p.workload.ID)
	if err != nil {
		return nil, err
	}
	canViewContent, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	mounts, err := workload.FileMountList(p.unit, p.workload, canViewContent)
	if err != nil {
		return nil, err
	}
	supported, err := workload.FilesSupported(p.unit, p.workload.ID)
	if err != nil {
		return nil, err
	}
	mounts = append(p.composeFiles(), mounts...)
	fileRows := []inertia.Props{}
	for _, mount := range mounts {
		if !canViewContent {
			mount.Content = ""
		}
		fileRows = append(fileRows, inertia.P("key", mount.Key, "path", mount.Path, "content", mount.Content, "mode", mount.Mode, "compose", mount.Compose))
	}
	canUpdate, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	at := func(action string) string { return p.link("project.cluster-application.storage." + action) }
	return inertia.P(
		"volumes", volumeRows, "retainedCopies", retained, "multipleServers", replicas > 1, "stackFromGit", p.stack != nil && !p.writesCompose(),
		"fileMountCount", len(mounts), "backupsUrl", "/project/"+url.PathEscape(p.project.UUID)+"/environment/"+url.PathEscape(p.environment.UUID)+"/cluster-application/"+url.PathEscape(p.workload.UUID)+"/backups",
		"canUpdate", canUpdate, "isStackService", p.stack != nil,
		"files", inertia.P("supported", supported, "canViewContent", canViewContent, "composeFromGit", p.stack != nil && !p.writesCompose(), "capability", "workload.files.v1",
			"writesCompose", p.writesCompose(), "rows", fileRows),
		"urls", inertia.P("addVolume", at("volume.add"), "removeVolume", at("volume.remove"), "deleteVolumeData", at("volume.delete-data"),
			"deleteVolumeCopy", at("volume.delete-copy"), "addFile", at("file.add"), "saveFile", at("file.save"), "removeFile", at("file.remove")),
	), nil
}

func textOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// answered is the handler of a storage action with an ability that answers a success message or an error toast.
func answered(ability string, sensitive bool, fn func(*page, apiwrite.Input) (*string, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var message *string
		var after func(context.Context) (string, error)
		_, err := opened(func(p *page) (_ *webauth.Response, err error) {
			if err := p.need(ability); err != nil {
				return nil, err
			}
			if sensitive {
				if err := p.need(clusternode.ReadSensitive); err != nil {
					return nil, err
				}
			}
			message, err = fn(p, p.Form())
			after = p.after
			return nil, err
		})(c)
		if err == nil && after != nil {
			var text string
			text, err = after(c)
			err = webauth.Translated(err)
			message = &text
		}
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return resources.Toasts(c, inertia.P("done", false), resourcepage.Failure(phpvalue.EscapeHTML(refusal.Message)))
		}
		if err != nil {
			return nil, err
		}
		if message == nil {
			return resources.Toasts(c, inertia.P("done", false))
		}
		return resources.Toasts(c, inertia.P("done", true), resourcepage.Success(phpvalue.EscapeHTML(*message)))
	}
}

var AddVolume = answered(clusternode.Write, false, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("newVolumeName", "nullable|string"), apiwrite.F("newVolumeMountPath", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	fields := map[string]string{"name": "newVolumeName", "mount_path": "newVolumeMountPath"}
	if p.stack != nil {
		if errs := workload.ValidateVolumeName(in.Text("newVolumeName")); errs.Any() {
			return nil, mappedErrors(&workload.Invalid{Errors: errs}, fields, "")
		}
		err := p.editCompose(func(file *nodestack.ComposeFile) error {
			return file.AddVolume(in.Text("newVolumeName"), in.Text("newVolumeMountPath"))
		}, saying("Volume added to the Compose file. Deploy the stack to mount it."))
		return nil, mappedErrors(err, fields, "newVolumeMountPath")
	}
	_, err := workload.CreateVolume(p.unit, p.workload.ID, in.Text("newVolumeName"), in.Text("newVolumeMountPath"))
	if err != nil {
		return nil, mappedErrors(err, fields, "newVolumeMountPath")
	}
	message := "Volume added. Redeploy the application to mount it."
	return &message, nil
})

var RemoveVolume = answered(clusternode.Write, false, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	uuid := in.Text("uuid")
	volume, err := workload.FindVolume(p.unit, p.workload, uuid)
	if err != nil {
		return nil, err
	}
	if volume == nil {
		return nil, webauth.Missing("NodeVolume")
	}
	if p.writesCompose() {
		inFile, id := false, p.workload.ID
		err := p.editCompose(func(file *nodestack.ComposeFile) error {
			inFile = file.RemoveVolume(volume.Path)
			return nil
		}, func(ctx context.Context, s *apiwrite.Service) (message string, err error) {
			err = s.InTx(ctx, func(u *apiwrite.Unit) error {
				message, err = removeVolume(u, id, uuid)
				return err
			})
			return message, err
		})
		if err != nil || inFile {
			return nil, err
		}
		p.after = nil
	}
	message, err := removeVolume(p.unit, p.workload.ID, uuid)
	return &message, err
})

func removeVolume(u *apiwrite.Unit, application int64, uuid string) (string, error) {
	outcome, err := workload.RemoveVolume(u, application, uuid)
	if outcome == "deleted" {
		return "Volume removed.", err
	}
	return "Volume removed from the configuration. Redeploy the application to unmount it. Its data stays until you delete it.", err
}

// DeleteVolumeData deletes a removed volume with its data.
var DeleteVolumeData = deleting("Volume data deleted.", func(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, uuid string) error {
	remove, owner := workload.DeleteVolumeData, w.ID
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := workload.FindVolume(u, w, uuid)
		if found != nil && found.Shared() {
			remove, owner = workload.DeleteStackVolumeData, *found.NodeStackID
		}
		return err
	}); err != nil {
		return err
	}
	volume, err := remove(ctx, s, clusternode.Link(), owner, uuid)
	if err == nil && volume == nil {
		return webauth.Missing("NodeVolume")
	}
	return err
})

// DeleteVolumeCopy deletes the data that a move left on the previous server.
var DeleteVolumeCopy = deleting("Retained copy deleted.", func(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, uuid string) error {
	found, err := workload.DeleteVolumeCopy(ctx, s, clusternode.Link(), w.ID, uuid)
	if err == nil && !found {
		return webauth.Missing("NodeVolumeCopy")
	}
	return err
})

// deleting is the handler of an action that sends a command to a Node, so it runs after the transaction that checks access.
func deleting(done string, run func(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, uuid string) error) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var w *models.NodeWorkload
		var uuid string
		var acting *apiwrite.Service
		if _, err := opened(func(p *page) (*webauth.Response, error) {
			if err := p.need(clusternode.Delete); err != nil {
				return nil, err
			}
			in := p.Form()
			if errs := in.Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
				return nil, webauth.Errors(errs)
			}
			w, uuid = p.workload, in.Text("uuid")
			acting = (&apiwrite.Call{Unit: p.unit}).Acting()
			return nil, nil
		})(c); err != nil {
			return nil, err
		}
		err := run(c, acting, w, uuid)
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return resources.Toasts(c, inertia.P("done", false), resourcepage.Failure(phpvalue.EscapeHTML(refusal.Message)))
		} else if err != nil {
			return nil, err
		}
		return resources.Toasts(c, inertia.P("done", true), resourcepage.Success(done))
	}
}

func mountsFromRows(rows []workload.FileMountRow) []*apiwrite.Map {
	list := []*apiwrite.Map{}
	for _, row := range rows {
		list = append(list, apiwrite.M("path", row.Path, "content", row.Content, "mode", row.Mode))
	}
	return list
}

func saveMounts(p *page, mounts []*apiwrite.Map) error {
	err := workload.SaveFileMounts(p.unit, p.workload.ID, mounts)
	var invalid *workload.Invalid
	if errors.As(err, &invalid) {
		return webauth.Fail("path", invalid.Errors.First())
	}
	return err
}

// exactContent is the content as the browser sent it. The input has no spaces and line breaks at its ends.
func exactContent(p *page) string {
	var body struct {
		Content string `json:"content"`
	}
	raw, err := io.ReadAll(p.R.Body)
	if err != nil || json.Unmarshal(raw, &body) != nil {
		return p.Input.String("content")
	}
	return body.Content
}

var AddFile = answered(clusternode.Write, true, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("path", "nullable|string"), apiwrite.F("content", "nullable|string"), apiwrite.F("mode", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if p.writesCompose() {
		err := p.editCompose(func(file *nodestack.ComposeFile) error { return file.SaveFile("", in.Text("path"), exactContent(p)) },
			saying("File added to the Compose file. Deploy the stack to mount it."))
		return nil, mappedErrors(err, map[string]string{"path": "path", "content": "content"}, "path")
	}
	rows, err := workload.FileMountList(p.unit, p.workload, true)
	if err != nil {
		return nil, err
	}
	mounts := mountsFromRows(rows)
	mounts = append(mounts, apiwrite.M("path", in.Text("path"), "content", exactContent(p), "mode", in.Text("mode")))
	if err := saveMounts(p, mounts); err != nil {
		return nil, err
	}
	message := "File mount added. Redeploy to mount it."
	return &message, nil
})

var SaveFile = answered(clusternode.Write, true, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("key", "required|string"), apiwrite.F("path", "nullable|string"), apiwrite.F("content", "nullable|string"), apiwrite.F("mode", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if previous := p.composeFilePath(in.Text("key")); previous != "" {
		err := p.editCompose(func(file *nodestack.ComposeFile) error {
			return file.SaveFile(previous, in.Text("path"), exactContent(p))
		},
			saying("File saved in the Compose file. Deploy the stack to apply it."))
		return nil, mappedErrors(err, map[string]string{"path": "path", "content": "content"}, "path")
	}
	rows, err := workload.FileMountList(p.unit, p.workload, true)
	if err != nil {
		return nil, err
	}
	found := false
	mounts := []*apiwrite.Map{}
	for _, row := range rows {
		if row.Key == in.Text("key") {
			found = true
			mounts = append(mounts, apiwrite.M("path", in.Text("path"), "content", exactContent(p), "mode", in.Text("mode")))
			continue
		}
		mounts = append(mounts, apiwrite.M("path", row.Path, "content", row.Content, "mode", row.Mode))
	}
	if !found {
		return nil, nil
	}
	if err := saveMounts(p, mounts); err != nil {
		return nil, err
	}
	message := "File mount saved. Redeploy to apply it."
	return &message, nil
})

var RemoveFile = answered(clusternode.Write, false, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("key", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if path := p.composeFilePath(in.Text("key")); path != "" {
		return nil, p.editCompose(func(file *nodestack.ComposeFile) error { file.RemoveFile(path); return nil },
			saying("File removed from the Compose file. The next deployment of the stack no longer mounts it."))
	}
	rows, err := workload.FileMountList(p.unit, p.workload, true)
	if err != nil {
		return nil, err
	}
	mounts := []*apiwrite.Map{}
	for _, row := range rows {
		if row.Key != in.Text("key") {
			mounts = append(mounts, apiwrite.M("path", row.Path, "content", row.Content, "mode", row.Mode))
		}
	}
	if err := saveMounts(p, mounts); err != nil {
		return nil, err
	}
	message := "File mount removed. The next deployment no longer mounts it."
	return &message, nil
})
