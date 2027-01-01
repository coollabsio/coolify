package clusterapps

import (
	"errors"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeclone"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const (
	resourceOperationsRoute      = "project.cluster-application.resource-operations"
	stackResourceOperationsRoute = "project.cluster-stack.resource-operations"
)

// operations is the Resource Operations section of a cluster application or database.
func (p *page) operations() (inertia.Props, error) {
	operations, err := p.moveProps()
	if err != nil {
		return nil, err
	}
	return inertia.P("operations", operations), nil
}

// operations is the Resource Operations section of a stack.
func (p *stackPage) operations() (inertia.Props, error) {
	operations, err := p.moveProps()
	if err != nil {
		return nil, err
	}
	return inertia.P("operations", operations), nil
}

func cloneFailed(c *webauth.Context, err error) (*webauth.Response, error) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
	}
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return resources.Error(c, phpvalue.EscapeHTML(invalid.Error()))
	}
	if invalid, ok := errors.AsType[*apiwrite.ValidationError](err); ok {
		return resources.Error(c, phpvalue.EscapeHTML(invalid.Message))
	}
	return nil, err
}

// CloneResource is ClusterResourceOperations::clone() for a cluster application or database.
func CloneResource(c *webauth.Context) (*webauth.Response, error) {
	var loaded *page
	var acting *apiwrite.Service
	var environmentID int64
	err := c.Write(func(u *apiwrite.Unit) error {
		p, err := open(c, u, c.Params["workload_uuid"])
		if err != nil {
			return err
		}
		if !p.owns(c.Params) {
			return webauth.Missing("NodeWorkload")
		}
		if p.workload.PreviewOfID != nil || p.workload.NodeStackID != nil {
			return webauth.Missing("NodeWorkload")
		}
		if err := p.need(clusternode.Write); err != nil {
			return err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("environmentId", "required|integer")); errs.Any() {
			return webauth.Errors(errs)
		}
		environmentID = apiwrite.Int(in.Get("environmentId"))
		loaded = p
		acting = (&apiwrite.Call{Unit: u}).Acting()
		return nil
	})
	if err != nil {
		return nil, err
	}
	clone, err := nodeclone.Workload(c, acting, loaded.workload, environmentID, nodeclone.Options{
		UserID: &c.User.ID, Actor: loaded.access, Sees: resourcepage.ConflictViewer{Context: c}.Sees,
	})
	if err != nil {
		return cloneFailed(c, err)
	}
	url, err := auditClone(c, acting, loaded.workload.TeamID, loaded.workload.UUID, loaded.workload.Name, "NodeWorkload",
		clone.UUID, environmentID, "project.cluster-application.show", "workload_uuid", clone.UUID)
	if err != nil {
		return nil, err
	}
	return resources.Toasts(c, inertia.P("redirect", url))
}

// CloneStack is ClusterResourceOperations::clone() for a cluster stack.
func CloneStack(c *webauth.Context) (*webauth.Response, error) {
	var loaded *stackPage
	var acting *apiwrite.Service
	var environmentID int64
	err := c.Write(func(u *apiwrite.Unit) error {
		p, err := openStack(c, u, c.Params["stack_uuid"])
		if err != nil {
			return err
		}
		if !p.owns(c.Params) {
			return webauth.Missing("NodeStack")
		}
		if err := p.need(clusternode.Write); err != nil {
			return err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("environmentId", "required|integer")); errs.Any() {
			return webauth.Errors(errs)
		}
		environmentID = apiwrite.Int(in.Get("environmentId"))
		loaded = p
		acting = (&apiwrite.Call{Unit: u}).Acting()
		return nil
	})
	if err != nil {
		return nil, err
	}
	clone, err := nodeclone.Stack(c, acting, loaded.stack, environmentID, nodeclone.Options{
		UserID: &c.User.ID, Actor: loaded.access, Sees: resourcepage.ConflictViewer{Context: c}.Sees,
	})
	if err != nil {
		return cloneFailed(c, err)
	}
	url, err := auditClone(c, acting, loaded.stack.TeamID, loaded.stack.UUID, loaded.stack.Name, "NodeStack",
		clone.UUID, environmentID, "project.cluster-stack.show", "stack_uuid", clone.UUID)
	if err != nil {
		return nil, err
	}
	return resources.Toasts(c, inertia.P("redirect", url))
}

func auditClone(c *webauth.Context, acting *apiwrite.Service, team int64, uuid, name, class string, cloneUUID string,
	environmentID int64, route, key, cloneKey string) (string, error) {
	var url string
	err := acting.InTx(c, func(u *apiwrite.Unit) error {
		environment, err := models.First[models.Environment](u.Ctx, "", "id=$1", environmentID)
		if err != nil {
			return err
		}
		var project *models.Project
		if environment != nil {
			project, err = models.FirstOwned[models.Project](u.Ctx, team, "", "id=$2", environment.ProjectID)
			if err != nil {
				return err
			}
		}
		if err := u.Audit("ui.resource.cloned", apiwrite.M("team_id", team, "resource_uuid", uuid, "resource_name", name,
			"resource_type", class, "environment_id", environmentID, "clone_uuid", cloneUUID)); err != nil {
			return err
		}
		if environment == nil || project == nil {
			url = c.Path("dashboard")
			return nil
		}
		url = c.Path(route, "project_uuid", project.UUID, "environment_uuid", environment.UUID, key, cloneKey)
		return nil
	})
	return url, err
}
