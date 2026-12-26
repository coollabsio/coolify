// Package places has the projects and environments that a user can open, with the access of the user.
package places

import (
	"database/sql"
	"slices"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Place is a project, and an environment of it when the route has one, with the access of the user in the team of the
// project.
type Place struct {
	Team        int64
	Access      *webauth.Access
	Project     *Project
	Environment *Environment
}

func (p *Place) Params() []string {
	params := []string{"project_uuid", p.Project.UUID}
	if p.Environment != nil {
		params = append(params, "environment_uuid", p.Environment.UUID)
	}
	return params
}

// Allows checks a level on the environment, or on the project when the route has no environment.
func (p *Place) Allows(level string) bool {
	environment := ""
	if p.Environment != nil {
		environment = p.Environment.UUID
	}
	return p.Access.Allows(level, p.Project.UUID, environment, "")
}

// Find finds the records of the route in the current team, or in every team of the user: a page keeps its record
// after a team switch in another tab. A record outside the grants of the user is not found.
func Find(c *webauth.Context, everyTeam bool) (*Place, error) {
	teams := []int64{c.Team.ID}
	if everyTeam {
		teams = teams[:0]
		for _, team := range c.User.OpenTeams() {
			teams = append(teams, team.ID)
		}
	}
	var out *Place
	err := webshell.Rows(c, `SELECT id,uuid,name,description,COALESCE(icon_path,''),COALESCE(icon_storage_type,''),icon_s3_storage_id,updated_at,created_at,team_id
 FROM projects WHERE team_id=ANY($1) AND uuid=$2`, func(rows *sql.Rows) error {
		p := &Project{}
		out = &Place{Project: p}
		var updated sql.NullTime
		if err := rows.Scan(&p.ID, &p.UUID, &p.Name, &p.Description, &p.Icon.Path, &p.Icon.Storage, &p.Icon.StorageID, &updated, &p.Created, &out.Team); err != nil {
			return err
		}
		p.Icon.Version = updated.Time.Unix()
		return nil
	}, teams, c.Params["project_uuid"])
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, webauth.Missing("Project")
	}
	if out.Access, err = c.AccessTo(out.Team); err != nil {
		return nil, err
	}
	if !out.Access.OpensProject(out.Project.UUID) {
		return nil, webauth.Missing("Project")
	}
	uuid := c.Params["environment_uuid"]
	if uuid == "" {
		return out, nil
	}
	if out.Project.Environments, err = OpenEnvironments(c, out); err != nil {
		return nil, err
	}
	at := slices.IndexFunc(out.Project.Environments, func(e Environment) bool { return e.UUID == uuid })
	if at < 0 {
		return nil, webauth.Missing("Environment")
	}
	out.Environment = &out.Project.Environments[at]
	return out, nil
}

// OpenEnvironments has the order of a query without ORDER BY, as in PHP.
func OpenEnvironments(c *webauth.Context, p *Place) ([]Environment, error) {
	out := []Environment{}
	err := webshell.Rows(c, `SELECT id,project_id,uuid,name,description FROM environments WHERE project_id=$1`, func(rows *sql.Rows) error {
		var e Environment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.UUID, &e.Name, &e.Description); err != nil {
			return err
		}
		if p.Access.OpensEnvironment(p.Project.UUID, e.UUID) {
			out = append(out, e)
		}
		return nil
	}, p.Project.ID)
	return out, err
}

// Breadcrumbs is ProjectBreadcrumbs::forProject() or forEnvironment(). The project switcher has the projects of the
// current team.
func Breadcrumbs(c *webauth.Context, p *Place) (inertia.Props, error) {
	return BreadcrumbsTo(c, p, "project.show")
}

// BreadcrumbsTo opens the other projects on the page with the name route.
func BreadcrumbsTo(c *webauth.Context, p *Place, route string) (inertia.Props, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	all, err := TeamProjects(c, access, "id")
	if err != nil {
		return nil, err
	}
	breadcrumbs := projectBreadcrumbs(c, all, p.Project, route)
	if p.Environment == nil {
		return breadcrumbs, nil
	}
	items := []inertia.Props{}
	for _, e := range p.Project.Environments {
		items = append(items, inertia.P("label", e.Name, "uuid", e.UUID, "href", c.Path("project.resource.index", "project_uuid", p.Project.UUID, "environment_uuid", e.UUID),
			"active", e.UUID == p.Environment.UUID))
	}
	return breadcrumbs.With("switchers", append(breadcrumbs.Get("switchers").([]inertia.Props), inertia.P("title", "Environments", "label", p.Environment.Name,
		"uuid", p.Environment.UUID, "items", items, "status", nil, "variant", "plain"))), nil
}

type Project struct {
	ID           int64
	UUID, Name   string
	Description  *string
	Icon         webauth.Image
	Created      sql.NullTime
	Environments []Environment
	Resources    int64
	Servers      []string
}

type Environment struct {
	ID, ProjectID int64
	UUID, Name    string
	Description   *string
	Resources     int64
}

// projectBreadcrumbs is ProjectBreadcrumbs::forProject(). Pass all projects of the team in the order of their id.
func projectBreadcrumbs(c *webauth.Context, all []*Project, current *Project, route string) inertia.Props {
	items := []inertia.Props{}
	for _, p := range all {
		items = append(items, inertia.P("label", p.Name, "uuid", p.UUID, "href", c.Path(route, "project_uuid", p.UUID), "active", p.UUID == current.UUID))
	}
	return inertia.P("context", nil, "switchers", []inertia.Props{inertia.P("title", "Projects", "label", current.Name, "uuid", current.UUID, "items", items, "status", nil)})
}

func (p *Place) Admin(c *webauth.Context) bool {
	team := c.User.TeamByID(p.Team)
	return team != nil && team.Admin()
}
