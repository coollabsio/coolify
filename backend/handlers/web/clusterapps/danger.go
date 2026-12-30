package clusterapps

import (
	"net/http"

	"app/handlers/web/resources"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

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
	return inertia.P("label", "application", "name", p.workload.Name, "canDelete", deletes, "checkboxes", []inertia.Props{},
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
	err := workload.QueueDelete(p.unit, p.workload, p.User.ID, coolifyOnly)
	if refusal, ok := err.(*workload.Refusal); ok {
		return resources.Toasts(p.Context, inertia.P(), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)})
	}
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.Path("project.resource.index", "project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID)))
}
