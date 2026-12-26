package main

import (
	"database/sql"
	"slices"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
)

// place is a project, and an environment of it when the route has one, with the access of the user in the team of the
// project.
type place struct {
	team        int64
	access      *webauth.Access
	project     *project
	environment *environment
}

func (p *place) params() []string {
	params := []string{"project_uuid", p.project.uuid}
	if p.environment != nil {
		params = append(params, "environment_uuid", p.environment.uuid)
	}
	return params
}

// allows checks a level on the environment, or on the project when the route has no environment.
func (p *place) allows(level string) bool {
	environment := ""
	if p.environment != nil {
		environment = p.environment.uuid
	}
	return p.access.Allows(level, p.project.uuid, environment, "")
}

// findPlace finds the records of the route in the current team, or in every team of the user: a page keeps its record
// after a team switch in another tab. A record outside the grants of the user is not found.
func findPlace(c *webauth.Context, everyTeam bool) (*place, error) {
	teams := []int64{c.Team.ID}
	if everyTeam {
		teams = teams[:0]
		for _, team := range c.User.OpenTeams() {
			teams = append(teams, team.ID)
		}
	}
	var out *place
	err := webshell.Rows(c, `SELECT id,uuid,name,description,COALESCE(icon_path,''),COALESCE(icon_storage_type,''),icon_s3_storage_id,updated_at,created_at,team_id
 FROM projects WHERE team_id=ANY($1) AND uuid=$2`, func(rows *sql.Rows) error {
		p := &project{}
		out = &place{project: p}
		var updated sql.NullTime
		if err := rows.Scan(&p.id, &p.uuid, &p.name, &p.description, &p.icon.Path, &p.icon.Storage, &p.icon.StorageID, &updated, &p.created, &out.team); err != nil {
			return err
		}
		p.icon.Version = updated.Time.Unix()
		return nil
	}, teams, c.Params["project_uuid"])
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, webauth.Missing("Project")
	}
	if out.access, err = c.AccessTo(out.team); err != nil {
		return nil, err
	}
	if !out.access.OpensProject(out.project.uuid) {
		return nil, webauth.Missing("Project")
	}
	uuid := c.Params["environment_uuid"]
	if uuid == "" {
		return out, nil
	}
	if out.project.environments, err = openEnvironments(c, out); err != nil {
		return nil, err
	}
	at := slices.IndexFunc(out.project.environments, func(e environment) bool { return e.uuid == uuid })
	if at < 0 {
		return nil, webauth.Missing("Environment")
	}
	out.environment = &out.project.environments[at]
	return out, nil
}

// openEnvironments has the order of a query without ORDER BY, as in PHP.
func openEnvironments(c *webauth.Context, p *place) ([]environment, error) {
	out := []environment{}
	err := webshell.Rows(c, `SELECT id,project_id,uuid,name,description FROM environments WHERE project_id=$1`, func(rows *sql.Rows) error {
		var e environment
		if err := rows.Scan(&e.id, &e.projectID, &e.uuid, &e.name, &e.description); err != nil {
			return err
		}
		if p.access.OpensEnvironment(p.project.uuid, e.uuid) {
			out = append(out, e)
		}
		return nil
	}, p.project.id)
	return out, err
}

// placeBreadcrumbs is ProjectBreadcrumbs::forProject() or forEnvironment(). The project switcher has the projects of the
// current team.
func placeBreadcrumbs(c *webauth.Context, p *place) (inertia.Props, error) {
	return placeBreadcrumbsTo(c, p, "project.show")
}

// placeBreadcrumbsTo opens the other projects on the page with the name route.
func placeBreadcrumbsTo(c *webauth.Context, p *place, route string) (inertia.Props, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	all, err := teamProjects(c, access, "id")
	if err != nil {
		return nil, err
	}
	breadcrumbs := projectBreadcrumbs(c, all, p.project, route)
	if p.environment == nil {
		return breadcrumbs, nil
	}
	items := []inertia.Props{}
	for _, e := range p.project.environments {
		items = append(items, inertia.P("label", e.name, "uuid", e.uuid, "href", c.Path("project.resource.index", "project_uuid", p.project.uuid, "environment_uuid", e.uuid),
			"active", e.uuid == p.environment.uuid))
	}
	return breadcrumbs.With("switchers", append(breadcrumbs.Get("switchers").([]inertia.Props), inertia.P("title", "Environments", "label", p.environment.name,
		"uuid", p.environment.uuid, "items", items, "status", nil, "variant", "plain"))), nil
}
