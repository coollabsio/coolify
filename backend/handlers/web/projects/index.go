// Package projects has the pages of projects and environments, with their lists, canvases, clone page and coolify.json link.
package projects

import (
	"database/sql"
	"fmt"
	"slices"
	"time"

	"app/internal/canvasview"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Index is ProjectController::index().
func Index(c *webauth.Context) (*webauth.Response, error) {
	if canvasview.Opens(c, "projects") {
		return c.Redirect(c.Path("project.canvas.index")), nil
	}
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := places.TeamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	environments, err := places.LoadEnvironments(c, access, projects, "")
	if err != nil {
		return nil, err
	}
	granted, inEnvironments, resources := access.Scope()
	// Names of servers of other teams stay hidden.
	err = webshell.Rows(c, `WITH r AS (`+places.VisibleResources+`), hosts AS (
 SELECT r.environment_id,d.server_id FROM r JOIN standalone_dockers d ON r.destination_type='App\Models\StandaloneDocker' AND d.id=r.destination_id
 UNION SELECT r.environment_id,d.server_id FROM r JOIN swarm_dockers d ON r.destination_type='App\Models\SwarmDocker' AND d.id=r.destination_id
 UNION SELECT r.environment_id,a.server_id FROM r JOIN additional_destinations a ON a.application_id=r.application_id)
 SELECT DISTINCT e.project_id,s.name FROM hosts h JOIN environments e ON e.id=h.environment_id
 JOIN servers s ON s.id=h.server_id AND s.team_id=$6 AND s.deleted_at IS NULL WHERE s.name IS NOT NULL ORDER BY s.name`, func(rows *sql.Rows) error {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		for _, p := range projects {
			if p.ID == id {
				p.Servers = append(p.Servers, name)
			}
		}
		return nil
	}, environments, access.WholeTeam(), granted, inEnvironments, resources, c.Team.ID)
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, p := range projects {
		slices.SortStableFunc(p.Servers, phpvalue.CompareNatural)
		icon, err := c.ImageURL(p.Icon, "project.icon", "project_uuid", p.UUID)
		if err != nil {
			return nil, err
		}
		href, created := c.Path("project.show", "project_uuid", p.UUID), "-"
		if len(p.Environments) == 1 {
			href = c.Path("project.resource.index", "project_uuid", p.UUID, "environment_uuid", p.Environments[0].UUID)
		}
		if p.Created.Valid {
			created = p.Created.Time.Format("Jan 2, 2006")
		}
		var settings, add any
		if access.Allows("write", p.UUID, "", "") {
			settings = c.Path("project.edit", "project_uuid", p.UUID)
		}
		if len(p.Environments) > 0 && access.Allows("write", p.UUID, p.Environments[0].UUID, "") {
			add = c.Path("project.resource.create", "project_uuid", p.UUID, "environment_uuid", p.Environments[0].UUID)
		}
		items = append(items, inertia.P("uuid", p.UUID, "name", p.Name, "description", p.Description, "iconUrl", icon, "href", href,
			"environmentCount", len(p.Environments), "resourceCount", p.Resources, "serverNames", p.Servers, "createdAt", created,
			"settingsHref", settings, "addResourceHref", add))
	}
	return c.Render("Project/Index", inertia.P("title", "Projects | Coolify", "projects", items, "viewMode", canvasview.ShownView(c, "projects", "grid"), "canCreate", access.Allows("write", "", "", ""),
		"urls", inertia.P("store", c.Path("project.index.store"), "saveView", c.Path("shell.list-view", "page", "projects"),
			"canvas", c.Path("project.canvas.index"), "onboarding", c.Path("onboarding"))))
}

// Show is ProjectShowController::show(). SwitchToResourceTeam ran before it, so the project is in the current team
// or the user is not a member of its team.
func Show(c *webauth.Context) (*webauth.Response, error) {
	at, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	if canvasview.Opens(c, "project") {
		return c.Redirect(c.Path("project.canvas", at.Params()...)), nil
	}
	return environmentsPage(c, at)
}

func environmentsPage(c *webauth.Context, at *places.Place) (*webauth.Response, error) {
	p, access := at.Project, at.Access
	environments, err := places.LoadEnvironments(c, access, []*places.Project{p}, "ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	links, err := configLinks(c, environments)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, at)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(p.Environments, func(a, b places.Environment) int { return compareEnvironments(a.Name, b.Name) })
	rows := []inertia.Props{}
	for _, e := range p.Environments {
		var config, settings, add any
		if link, ok := links[e.ID]; ok && access.Allows("read", p.UUID, e.UUID, "") {
			config = link.props(c.Path("project.environment.configuration", "project_uuid", p.UUID, "environment_uuid", e.UUID))
		}
		if access.Allows("write", p.UUID, e.UUID, "") {
			settings = c.Path("project.environment.edit", "project_uuid", p.UUID, "environment_uuid", e.UUID)
			add = c.Path("project.resource.create", "project_uuid", p.UUID, "environment_uuid", e.UUID)
		}
		rows = append(rows, inertia.P("uuid", e.UUID, "name", e.Name, "description", e.Description, "resourceCount", e.Resources, "config", config,
			"href", c.Path("project.resource.index", "project_uuid", p.UUID, "environment_uuid", e.UUID), "settingsHref", settings, "addResourceHref", add))
	}
	var edit, create any
	if access.Allows("write", p.UUID, "", "") {
		edit, create = c.Path("project.edit", "project_uuid", p.UUID), c.Path("project.environment.store", "project_uuid", p.UUID)
	}
	return c.Render("Project/Show", inertia.P(
		"title", phpvalue.Shorten(p.Name, 10)+" > Environments | Coolify",
		"project", inertia.P("uuid", p.UUID, "name", p.Name, "editUrl", edit, "listUrl", c.Path("project.show", "project_uuid", p.UUID),
			"canvasUrl", c.Path("project.canvas", "project_uuid", p.UUID)),
		"environments", rows, "viewMode", canvasview.ShownView(c, "project", "grid"), "createEnvironmentUrl", create, "listViewUrl", c.Path("shell.list-view", "page", "project"),
		"breadcrumbs", breadcrumbs))
}

// compareEnvironments is Environment::compareNames().
func compareEnvironments(a, b string) int {
	rank := func(name string) int {
		if i := slices.Index([]string{"production", "staging", "development"}, phpvalue.ASCIILower(name)); i >= 0 {
			return i
		}
		return 3
	}
	if n := rank(a) - rank(b); n != 0 {
		return n
	}
	return phpvalue.CompareNatural(a, b)
}

// syncState is the coolify.json badge of an environment, from ConfigSyncStatus and configSyncSummary().
type syncState struct{ label, title, color string }

func (s syncState) props(href string) inertia.Props {
	return inertia.P("label", s.label, "title", "coolify.json: "+s.title, "href", href, "dotClass", s.color)
}

func configLinks(c *webauth.Context, environments []int64) (map[int64]syncState, error) {
	const (
		success, warning, failed = "bg-emerald-500", "bg-warning", "bg-red-500"
		progress, neutral        = "bg-coollabs dark:bg-brand-light animate-pulse", "bg-neutral-400 dark:bg-neutral-500"
	)
	out := map[int64]syncState{}
	err := webshell.Rows(c, `SELECT l.environment_id,l.suspended_at,l.mode,r.status,COALESCE(r.commit_sha,''),
 CASE WHEN jsonb_typeof(r.plan::jsonb->'changes') ='array' THEN jsonb_array_length(r.plan::jsonb->'changes') ELSE 0 END
 FROM environment_config_links l LEFT JOIN LATERAL (SELECT status,commit_sha,plan FROM environment_config_revisions
 WHERE link_id=l.id AND status NOT IN ('skipped','superseded') ORDER BY id DESC LIMIT 1) r ON TRUE WHERE l.environment_id=ANY($1)`, func(rows *sql.Rows) error {
		var id, changes int64
		var suspended *time.Time
		var kind, commit string
		var status *string
		if err := rows.Scan(&id, &suspended, &kind, &status, &commit, &changes); err != nil {
			return err
		}
		if len(commit) > 7 {
			commit = commit[:7]
		}
		suffix := func(before, separator string) string {
			if commit == "" || commit == "0" {
				return before
			}
			return before + separator + commit
		}
		switch {
		case suspended != nil:
			out[id] = syncState{"Sync paused", "Sync paused", neutral}
		case status == nil && kind == "git":
			out[id] = syncState{"Not synced yet", "Waiting for the first push", neutral}
		case status == nil:
			out[id] = syncState{"Not synced yet", "Waiting for the first file", neutral}
		case *status == "applied":
			out[id] = syncState{"Synced", suffix("Synced", " · "), success}
		case *status == "applying" || *status == "planned":
			out[id] = syncState{"Applying", suffix("Applying", " "), progress}
		case *status == "waiting_approval" && changes == 1:
			out[id] = syncState{"Needs approval", "1 change needs approval", warning}
		case *status == "waiting_approval":
			out[id] = syncState{"Needs approval", fmt.Sprintf("%d changes need approval", changes), warning}
		default:
			out[id] = syncState{"Sync failed", "Sync failed", failed}
		}
		return nil
	}, environments)
	return out, err
}
