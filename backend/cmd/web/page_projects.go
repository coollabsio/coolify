package main

import (
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/inertia"
	"app/internal/webauth"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("project.index", projectList)
		app.Handle("project.show", projectPage)
	})
}

func viewCookie(c *webauth.Context, page string) string {
	return "coolify_" + strconv.FormatInt(c.User.ID, 10) + "_" + page + "_view"
}

// opensCanvas is RemembersCanvasView::prefersCanvasView(): the user left the list on the canvas. A ?view= link picks the
// list again.
func opensCanvas(c *webauth.Context, page string) bool {
	if asked := c.Query("view"); slices.Contains([]string{"table", "grid", "list"}, asked) {
		c.Cookies.Forever(viewCookie(c, page), asked)
		return false
	}
	return c.Cookies.Get(viewCookie(c, page)) == "canvas"
}

// listView is the view of a list, or canvas when the user left the list on the canvas.
func listView(c *webauth.Context, page, standard string) (view string, canvas bool) {
	if opensCanvas(c, page) {
		return "", true
	}
	return shownView(c, page, standard), false
}

// shownView is RemembersCanvasView::listView().
func shownView(c *webauth.Context, page, standard string) string {
	for _, view := range []string{c.Query("view"), c.Cookies.Get(viewCookie(c, page))} {
		if view == "table" || view == "grid" {
			return view
		}
	}
	return standard
}

type project struct {
	id           int64
	uuid, name   string
	description  *string
	icon         webauth.Image
	created      sql.NullTime
	environments []environment
	resources    int64
	servers      []string
}

type environment struct {
	id, projectID int64
	uuid, name    string
	description   *string
	resources     int64
}

var resourceTables = []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_keydbs", "standalone_dragonflies",
	"standalone_clickhouses", "standalone_influxdbs", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs", "standalone_sqlites"}

// visibleResources selects the resources of environments ($1) that the user can see: all when $2 is true, else those of the
// granted projects ($3) and environments ($4) and the granted ones ($5).
var visibleResources = func() string {
	selects := make([]string, 0, len(resourceTables))
	for _, table := range resourceTables {
		application := "NULL::bigint"
		if table == "applications" {
			application = "r.id"
		}
		selects = append(selects, `SELECT r.environment_id,r.destination_type,r.destination_id,`+application+` AS application_id FROM `+table+` r
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE e.id=ANY($1) AND r.deleted_at IS NULL AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5))`)
	}
	return strings.Join(selects, " UNION ALL ")
}()

// teamProjects returns the projects of the current team that the user can open.
func teamProjects(c *webauth.Context, access *webauth.Access, order string) ([]*project, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT id,uuid,name,description,COALESCE(icon_path,''),COALESCE(icon_storage_type,''),icon_s3_storage_id,updated_at,created_at
 FROM projects WHERE team_id=$1 ORDER BY `+order, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*project{}
	for rows.Next() {
		p := &project{servers: []string{}}
		var updated sql.NullTime
		if err := rows.Scan(&p.id, &p.uuid, &p.name, &p.description, &p.icon.Path, &p.icon.Storage, &p.icon.StorageID, &updated, &p.created); err != nil {
			return nil, err
		}
		p.icon.Version = updated.Time.Unix()
		if access.OpensProject(p.uuid) {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// projectEnvironments adds the environments that the user can open, with their number of visible resources.
func projectEnvironments(c *webauth.Context, access *webauth.Access, projects []*project, order string) (environments []int64, err error) {
	byID, ids := map[int64]*project{}, []int64{}
	for _, p := range projects {
		byID[p.id], ids = p, append(ids, p.id)
	}
	granted, inEnvironments, resources := access.Scope()
	environments = []int64{}
	err = scan(c, `SELECT id,project_id,uuid,name,description FROM environments WHERE project_id=ANY($1) `+order, func(rows *sql.Rows) error {
		var e environment
		if err := rows.Scan(&e.id, &e.projectID, &e.uuid, &e.name, &e.description); err != nil {
			return err
		}
		if p := byID[e.projectID]; access.OpensEnvironment(p.uuid, e.uuid) {
			p.environments, environments = append(p.environments, e), append(environments, e.id)
		}
		return nil
	}, ids)
	if err != nil {
		return nil, err
	}
	err = scan(c, `SELECT environment_id,count(*) FROM (`+visibleResources+`) r GROUP BY environment_id`, func(rows *sql.Rows) error {
		var id, count int64
		if err := rows.Scan(&id, &count); err != nil {
			return err
		}
		for _, p := range projects {
			for i := range p.environments {
				if p.environments[i].id == id {
					p.environments[i].resources = count
					p.resources += count
				}
			}
		}
		return nil
	}, environments, access.WholeTeam(), granted, inEnvironments, resources)
	return environments, err
}

func scan(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	rows, err := c.App.DB.QueryContext(c, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// projectList is ProjectController::index().
func projectList(c *webauth.Context) (*webauth.Response, error) {
	if opensCanvas(c, "projects") {
		return c.Redirect(c.Path("project.canvas.index")), nil
	}
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := teamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	environments, err := projectEnvironments(c, access, projects, "")
	if err != nil {
		return nil, err
	}
	granted, inEnvironments, resources := access.Scope()
	// Names of servers of other teams stay hidden.
	err = scan(c, `WITH r AS (`+visibleResources+`), hosts AS (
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
			if p.id == id {
				p.servers = append(p.servers, name)
			}
		}
		return nil
	}, environments, access.WholeTeam(), granted, inEnvironments, resources, c.Team.ID)
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, p := range projects {
		slices.SortStableFunc(p.servers, compareNatural)
		icon, err := c.ImageURL(p.icon, "project.icon", "project_uuid", p.uuid)
		if err != nil {
			return nil, err
		}
		href, created := c.Path("project.show", "project_uuid", p.uuid), "-"
		if len(p.environments) == 1 {
			href = c.Path("project.resource.index", "project_uuid", p.uuid, "environment_uuid", p.environments[0].uuid)
		}
		if p.created.Valid {
			created = p.created.Time.Format("Jan 2, 2006")
		}
		var settings, add any
		if access.Allows("write", p.uuid, "", "") {
			settings = c.Path("project.edit", "project_uuid", p.uuid)
		}
		if len(p.environments) > 0 && access.Allows("write", p.uuid, p.environments[0].uuid, "") {
			add = c.Path("project.resource.create", "project_uuid", p.uuid, "environment_uuid", p.environments[0].uuid)
		}
		items = append(items, inertia.P("uuid", p.uuid, "name", p.name, "description", p.description, "iconUrl", icon, "href", href,
			"environmentCount", len(p.environments), "resourceCount", p.resources, "serverNames", p.servers, "createdAt", created,
			"settingsHref", settings, "addResourceHref", add))
	}
	return c.Render("Project/Index", inertia.P("title", "Projects | Coolify", "projects", items, "viewMode", shownView(c, "projects", "grid"), "canCreate", access.Allows("write", "", "", ""),
		"urls", inertia.P("store", c.Path("project.index.store"), "saveView", c.Path("shell.list-view", "page", "projects"),
			"canvas", c.Path("project.canvas.index"), "onboarding", c.Path("onboarding"))))
}

// projectPage is ProjectShowController::show(). SwitchToResourceTeam ran before it, so the project is in the current team
// or the user is not a member of its team.
func projectPage(c *webauth.Context) (*webauth.Response, error) {
	at, err := findPlace(c, false)
	if err != nil {
		return nil, err
	}
	if opensCanvas(c, "project") {
		return c.Redirect(c.Path("project.canvas", at.params()...)), nil
	}
	return environmentsPage(c, at)
}

func environmentsPage(c *webauth.Context, at *place) (*webauth.Response, error) {
	p, access := at.project, at.access
	environments, err := projectEnvironments(c, access, []*project{p}, "ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	links, err := configLinks(c, environments)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, at)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(p.environments, func(a, b environment) int { return compareEnvironments(a.name, b.name) })
	rows := []inertia.Props{}
	for _, e := range p.environments {
		var config, settings, add any
		if link, ok := links[e.id]; ok {
			config = link.props(c.Path("project.environment.configuration", "project_uuid", p.uuid, "environment_uuid", e.uuid))
		}
		if access.Allows("write", p.uuid, e.uuid, "") {
			settings = c.Path("project.environment.edit", "project_uuid", p.uuid, "environment_uuid", e.uuid)
			add = c.Path("project.resource.create", "project_uuid", p.uuid, "environment_uuid", e.uuid)
		}
		rows = append(rows, inertia.P("uuid", e.uuid, "name", e.name, "description", e.description, "resourceCount", e.resources, "config", config,
			"href", c.Path("project.resource.index", "project_uuid", p.uuid, "environment_uuid", e.uuid), "settingsHref", settings, "addResourceHref", add))
	}
	var edit, create any
	if access.Allows("write", p.uuid, "", "") {
		edit, create = c.Path("project.edit", "project_uuid", p.uuid), c.Path("project.environment.store", "project_uuid", p.uuid)
	}
	return c.Render("Project/Show", inertia.P(
		"title", limit(p.name, 10)+" > Environments | Coolify",
		"project", inertia.P("uuid", p.uuid, "name", p.name, "editUrl", edit, "listUrl", c.Path("project.show", "project_uuid", p.uuid),
			"canvasUrl", c.Path("project.canvas", "project_uuid", p.uuid)),
		"environments", rows, "viewMode", shownView(c, "project", "grid"), "createEnvironmentUrl", create, "listViewUrl", c.Path("shell.list-view", "page", "project"),
		"breadcrumbs", breadcrumbs))
}

// projectBreadcrumbs is ProjectBreadcrumbs::forProject(). Pass all projects of the team in the order of their id.
func projectBreadcrumbs(c *webauth.Context, all []*project, current *project, route string) inertia.Props {
	items := []inertia.Props{}
	for _, p := range all {
		items = append(items, inertia.P("label", p.name, "uuid", p.uuid, "href", c.Path(route, "project_uuid", p.uuid), "active", p.uuid == current.uuid))
	}
	return inertia.P("context", nil, "switchers", []inertia.Props{inertia.P("title", "Projects", "label", current.name, "uuid", current.uuid, "items", items, "status", nil)})
}

// compareEnvironments is Environment::compareNames().
func compareEnvironments(a, b string) int {
	rank := func(name string) int {
		if i := slices.Index([]string{"production", "staging", "development"}, strings.ToLower(name)); i >= 0 {
			return i
		}
		return 3
	}
	if n := rank(a) - rank(b); n != 0 {
		return n
	}
	return compareNatural(a, b)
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
	err := scan(c, `SELECT l.environment_id,l.suspended_at,l.mode,r.status,COALESCE(r.commit_sha,''),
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
