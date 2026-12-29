package projects

import (
	"cmp"

	"app/internal/canvasview"
	"app/internal/inertia"
	"app/internal/places"
	"app/internal/webauth"
)

const onlyAdminsMove = "Only team admins can move cards and edit links."

func IndexCanvas(c *webauth.Context) (*webauth.Response, error) {
	canvasview.Remember(c, "projects")
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Projects", inertia.P("title", "Projects > Canvas | Coolify",
		"canvas", canvasview.Dataset(c, c.Team.ID, "endpoint", "/projects/canvas", "empty", "No resources in your projects yet", "viewOnly", onlyAdminsMove),
		"listUrl", c.Path("project.index"), "storeProjectUrl", canvasview.LinkIf(c, writes, "project.canvas.index.store")))
}

func StoreFromCanvas(c *webauth.Context) (*webauth.Response, error) {
	path, err := places.CreateProject(c)
	if err == nil {
		return c.Redirect(path), nil
	}
	return canvasview.Failed(c, err, false, c.Path("project.canvas.index"), func(inertia.Props) (*webauth.Response, error) { return IndexCanvas(c) })
}

func Canvas(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	canvasview.Remember(c, "project")
	return projectCanvas(c, p)
}

func projectCanvas(c *webauth.Context, p *places.Place) (*webauth.Response, error) {
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	updates := p.Access.Allows("write", p.Project.UUID, "", "")
	return c.Render("Canvas/Project", inertia.P("title", p.Project.Name+" > Canvas | Coolify",
		"canvas", canvasview.Dataset(c, p.Team, "endpoint", "/projects/"+p.Project.UUID+"/canvas", "empty", "No resources in this project yet", "viewOnly", onlyAdminsMove),
		"projectName", p.Project.Name,
		"urls", inertia.P("list", c.Path("project.show", p.Params()...), "settings", canvasview.LinkIf(c, updates, "project.edit", p.Params()...),
			"storeEnvironment", canvasview.LinkIf(c, updates, "project.canvas.environment.store", p.Params()...)),
		"breadcrumbs", breadcrumbs))
}

func StoreEnvironmentFromCanvas(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	uuid, err := places.CreateEnvironment(c, p)
	if err == nil {
		return c.Redirect(c.Path("project.resource.index", "project_uuid", p.Project.UUID, "environment_uuid", uuid)), nil
	}
	return canvasview.Failed(c, err, false, c.Path("project.canvas", p.Params()...), func(inertia.Props) (*webauth.Response, error) { return projectCanvas(c, p) })
}

func EnvironmentCanvas(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	canvasview.Remember(c, "environment")
	creates, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	var create any
	if creates {
		create = c.Path("deploy-canvas") + "?project=" + p.Project.UUID + "&environment=" + p.Environment.UUID
	}
	return c.Render("Canvas/Environment", inertia.P("title", p.Environment.Name+" > Canvas | Coolify",
		"canvas", canvasview.Dataset(c, p.Team, "project", p.Project.UUID, "environment", p.Environment.UUID, "new", cmp.Or(create, any(""))),
		"environmentName", p.Environment.Name,
		"urls", inertia.P("list", c.Path("project.resource.index", p.Params()...), "canvas", c.Path("project.environment.canvas", p.Params()...),
			"sharedVariables", c.Path("shared-variables.environment.show", p.Params()...),
			"settings", canvasview.LinkIf(c, p.Access.Allows("write", p.Project.UUID, "", ""), "project.environment.edit", p.Params()...), "newResource", create),
		"breadcrumbs", breadcrumbs))
}
