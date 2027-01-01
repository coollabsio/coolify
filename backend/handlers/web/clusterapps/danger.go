package clusterapps

import (
	"net/http"
	"slices"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const deleteVolumes = "delete_volumes"

func (p *page) danger() (inertia.Props, error) {
	deletes, err := p.may(clusternode.Delete)
	if err != nil {
		return nil, err
	}
	unreachable, err := models.Pluck[models.Node, string](p.unit.Ctx, "name", "name",
		"NOT is_reachable AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", p.workload.ID)
	if err != nil {
		return nil, err
	}
	volumes, err := models.Exists[models.NodeVolume](p.unit.Ctx, "node_workload_id=$1", p.workload.ID)
	if err != nil {
		return nil, err
	}
	label := p.kindLabel()
	checkboxes := []inertia.Props{}
	if volumes {
		checkboxes = append(checkboxes, inertia.P("id", deleteVolumes, "checked", true,
			"label", "Permanently delete the persistent volumes of this "+label+" and their retained copies on every server."))
	}
	return inertia.P("label", label, "name", p.workload.Name, "canDelete", deletes, "checkboxes", checkboxes,
		"unreachableServers", append([]string{}, unreachable...),
		"urls", inertia.P("delete", p.link(dangerRoute+".delete"), "deleteFromCoolifyOnly", p.link(dangerRoute+".delete-from-coolify-only"))), nil
}

var (
	Delete                = opened(func(p *page) (*webauth.Response, error) { return p.delete(false) })
	DeleteFromCoolifyOnly = opened(func(p *page) (*webauth.Response, error) { return p.delete(true) })
)

func (p *page) delete(coolifyOnly bool) (*webauth.Response, error) {
	if err := p.need(clusternode.Delete); err != nil {
		return nil, err
	}
	if err := p.EnsurePassword(p.Input.String("password")); err != nil {
		return nil, err
	}
	volumes := false
	if !coolifyOnly {
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("selectedActions", "present|array"), apiwrite.F("selectedActions.*", "string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		selected, _ := in.Get("selectedActions").([]any)
		volumes = slices.Contains(selected, any(deleteVolumes))
	}
	err := workload.QueueDelete(p.unit, p.workload, p.User.ID, coolifyOnly, volumes)
	if refusal, ok := err.(*workload.Refusal); ok {
		return resources.Toasts(p.Context, inertia.P(), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)})
	}
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.Path("project.resource.index", "project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID)))
}
