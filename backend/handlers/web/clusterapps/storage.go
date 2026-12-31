package clusterapps

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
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
	volumes, err := models.List[models.NodeVolume](p.unit.Ctx, "id", "node_workload_id=$1", p.workload.ID)
	if err != nil {
		return nil, err
	}
	nodeIDs := []int64{}
	for _, volume := range volumes {
		if volume.NodeID != nil {
			nodeIDs = append(nodeIDs, *volume.NodeID)
		}
	}
	copies, err := models.List[models.NodeVolumeCopy](p.unit.Ctx, "id", "node_volume_id IN (SELECT id FROM node_volumes WHERE node_workload_id=$1)", p.workload.ID)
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
		"backupable_type=$1 AND enabled AND backupable_id IN (SELECT id FROM node_volumes WHERE node_workload_id=$2)", `App\Models\NodeVolume`, p.workload.ID)
	if err != nil {
		return nil, err
	}
	backups := map[int64]string{}
	for _, schedule := range backupSchedules {
		if _, exists := backups[schedule.BackupableID]; !exists {
			backups[schedule.BackupableID] = schedule.UUID
		}
	}
	slices.SortStableFunc(volumes, func(a, b *models.NodeVolume) int { return strings.Compare(textOf(a.MountPath), textOf(b.MountPath)) })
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
				retained = append(retained, inertia.P("uuid", copy.UUID, "volume", volume.Name, "mountPath", textOf(volume.MountPath),
					"server", copyServer, "deleteAfter", deleteAfter))
			}
		}
		status := workload.VolumeInventoryStatus(volume, node, now)
		volumeRows = append(volumeRows, inertia.P("uuid", volume.UUID, "backupUrl", backup, "name", volume.Name,
			"mountPath", textOf(volume.MountPath), "server", server, "detached", volume.DetachedAt != nil, "status", status,
			"receiving", receiving, "readOnly", false, "sharedWith", nil))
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
	fileRows := []inertia.Props{}
	for _, mount := range mounts {
		fileRows = append(fileRows, inertia.P("key", mount.Key, "path", mount.Path, "content", mount.Content, "mode", mount.Mode, "compose", false))
	}
	canUpdate, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	at := func(action string) string { return p.link("project.cluster-application.storage." + action) }
	return inertia.P(
		"volumes", volumeRows, "retainedCopies", retained, "multipleServers", replicas > 1, "stackFromGit", false,
		"fileMountCount", len(mounts), "backupsUrl", "/project/"+url.PathEscape(p.project.UUID)+"/environment/"+url.PathEscape(p.environment.UUID)+"/cluster-application/"+url.PathEscape(p.workload.UUID)+"/backups",
		"canUpdate", canUpdate, "isStackService", false,
		"files", inertia.P("supported", supported, "canViewContent", canViewContent, "composeFromGit", false, "capability", "workload.files.v1",
			"writesCompose", false, "rows", fileRows),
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
		var response *webauth.Response
		err := c.Write(func(u *apiwrite.Unit) error {
			p, err := open(c, u, c.Params["workload_uuid"])
			if err != nil {
				return err
			}
			if !p.owns(c.Params) {
				return webauth.Missing("NodeWorkload")
			}
			if err := p.need(ability); err != nil {
				return err
			}
			if sensitive {
				if err := p.need(clusternode.ReadSensitive); err != nil {
					return err
				}
			}
			message, err := fn(p, p.Form())
			if err == nil {
				if message == nil {
					response, err = resources.Toasts(p.Context, inertia.P("done", false))
				} else {
					response, err = resources.Toasts(p.Context, inertia.P("done", true), resources.Toast{Type: "success", Title: "Success", Text: phpvalue.EscapeHTML(*message)})
				}
				return err
			}
			if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
				response, err = resources.Toasts(p.Context, inertia.P("done", false), resourcepage.Failure(phpvalue.EscapeHTML(refusal.Message)))
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		return response, nil
	}
}

var AddVolume = answered(clusternode.Write, false, func(p *page, in apiwrite.Input) (*string, error) {
	if errs := in.Validate(nil, apiwrite.F("newVolumeName", "nullable|string"), apiwrite.F("newVolumeMountPath", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	_, err := workload.CreateVolume(p.unit, p.workload.ID, in.Text("newVolumeName"), in.Text("newVolumeMountPath"))
	if err != nil {
		return nil, mappedErrors(err, map[string]string{"name": "newVolumeName", "mount_path": "newVolumeMountPath"}, "newVolumeMountPath")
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
	outcome, err := workload.RemoveVolume(p.unit, p.workload.ID, uuid)
	if err != nil {
		return nil, err
	}
	message := "Volume removed from the configuration. Redeploy the application to unmount it. Its data stays until you delete it."
	if outcome == "deleted" {
		message = "Volume removed."
	}
	return &message, nil
})

// DeleteVolumeData deletes a removed volume with its data.
var DeleteVolumeData = deleting("Volume data deleted.", func(ctx context.Context, s *apiwrite.Service, application int64, uuid string) error {
	volume, err := workload.DeleteVolumeData(ctx, s, clusternode.Link(), application, uuid)
	if err == nil && volume == nil {
		return webauth.Missing("NodeVolume")
	}
	return err
})

// DeleteVolumeCopy deletes the data that a move left on the previous server.
var DeleteVolumeCopy = deleting("Retained copy deleted.", func(ctx context.Context, s *apiwrite.Service, application int64, uuid string) error {
	found, err := workload.DeleteVolumeCopy(ctx, s, clusternode.Link(), application, uuid)
	if err == nil && !found {
		return webauth.Missing("NodeVolumeCopy")
	}
	return err
})

// deleting is the handler of an action that sends a command to a Node, so it runs after the transaction that checks access.
func deleting(done string, run func(ctx context.Context, s *apiwrite.Service, application int64, uuid string) error) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var application int64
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
			application, uuid = p.workload.ID, in.Text("uuid")
			acting = (&apiwrite.Call{Unit: p.unit}).Acting()
			return nil, nil
		})(c); err != nil {
			return nil, err
		}
		err := run(c, acting, application, uuid)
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
