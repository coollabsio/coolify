package main

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webservers"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		canvasRead(app, "servers/canvas", serversGraph)
		canvasRead(app, "dashboard/canvas", dashboardGraph)
		canvasRead(app, "servers/{uuid}/canvas", serverGraph)
		canvasRead(app, "servers/{uuid}/canvas/containers", serverContainers)
		canvasRead(app, "servers/{uuid}/canvas/usage", serverUsage)
	})
	canvasWrites["PATCH canvas/api/servers/canvas/positions"] = saveZones("server")
	canvasWrites["PATCH canvas/api/dashboard/canvas/positions"] = saveZones("server")
}

// zoneServer is a server with the facts in the header of its zone.
type zoneServer struct {
	id         int64
	uuid, name string
	details    inertia.Props
	position   any
}

// servers lists the servers of the team, or the one with the UUID.
func (c *canvasAPI) servers(uuid string) ([]*zoneServer, error) {
	out := []*zoneServer{}
	return out, webshell.Rows(c.Context, `SELECT s.id,s.uuid,s.name,s.server_metadata,s.proxy,s.canvas_position,COALESCE(t.is_reachable AND t.is_metrics_enabled,false)
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL AND ($2='' OR s.uuid=$2) ORDER BY s.name`, func(rows *sql.Rows) error {
		s := &zoneServer{}
		var metadata, proxy, saved []byte
		var live bool
		if err := rows.Scan(&s.id, &s.uuid, &s.name, &metadata, &proxy, &saved, &live); err != nil {
			return err
		}
		s.position = storedPosition(saved)
		facts, current := positionsOf(metadata), positionsOf(proxy)
		number := func(name string) any {
			if facts.Get(name) == nil {
				return nil
			}
			return apiwrite.Int(facts.Get(name))
		}
		var running, usage any
		if kind := apiwrite.String(current.Get("type")); apiwrite.Bool(kind) && kind != "NONE" {
			running = inertia.P("type", kind, "status", current.Get("status"))
		}
		if live {
			usage = "/servers/" + s.uuid + "/canvas/usage"
		}
		s.details = inertia.P("os", facts.Get("os"), "arch", facts.Get("arch"), "cpus", number("cpus"), "memory_bytes", number("memory_bytes"),
			"uptime_since", facts.Get("uptime_since"), "proxy", running, "usage_endpoint", usage)
		out = append(out, s)
		return nil
	}, c.Team.ID, uuid)
}

// serverPayload is ServerCanvas::payload(). single is the only server of the canvas, or nil.
func (c *canvasAPI) serverPayload(servers []*zoneServer, single *zoneServer) (inertia.Props, error) {
	projects, err := teamProjects(c.Context, c.access, "id")
	if err != nil {
		return nil, err
	}
	byID, ids := map[int64]*project{}, []int64{}
	for _, p := range projects {
		byID[p.id], ids = p, append(ids, p.id)
	}
	environments, err := c.environments(ids, "e.id")
	if err != nil {
		return nil, err
	}
	resources, err := c.resources(nil)
	if err != nil {
		return nil, err
	}
	g, err := c.graph(resources)
	if err != nil {
		return nil, err
	}
	shows := func(uuid string) bool {
		return slices.ContainsFunc(servers, func(s *zoneServer) bool { return uuid != "" && s.uuid == uuid })
	}
	var cards []*card
	shown, filled := map[string]bool{}, map[string]bool{}
	nodes := []inertia.Props{}
	for _, node := range g.cards {
		if !shows(node.zone) {
			// A resource on an additional server is in the zone of that server.
			at := slices.IndexFunc(node.extra, shows)
			if at < 0 {
				continue
			}
			node.zone = node.extra[at]
			node.props = node.props.With("zone", node.zone)
		}
		node.owned(c.Context, node.context())
		cards, nodes = append(cards, node), append(nodes, node.props)
		shown[node.uuid], filled[node.zone] = true, true
	}
	edits, zones := c.Team.Admin(), []inertia.Props{}
	if single == nil {
		places := projectZones(cards)
		fallback := emptyZone
		if len(servers) > 0 {
			fallback = servers[0].uuid
		}
		for _, e := range environments {
			if slices.ContainsFunc(resources, func(r *teamResource) bool { return r.environmentID == e.id }) {
				continue
			}
			p := byID[e.projectID]
			zone := cmp.Or(places[p.uuid], fallback)
			filled[zone] = true
			nodes = append(nodes, c.emptyCard(p, &e, zone, p.name+" / "+e.name, edits))
		}
	}
	serverIDs := []int64{}
	for _, s := range servers {
		serverIDs = append(serverIDs, s.id)
	}
	details, err := c.zones(serverIDs)
	if err != nil {
		return nil, err
	}
	for _, s := range servers {
		at := s.position
		if single != nil {
			at = nil
		}
		zones = append(zones, details[s.id].With("details", s.details).With("position", at))
		if !filled[s.uuid] {
			nodes = append(nodes, inertia.P("id", "empty-server:"+s.uuid, "type", "empty", "name", "No resources yet", "subtitle", "Open to see this server", "status", nil,
				"zone", s.uuid, "extra_zones", []string{}, "urls", []string{}, "children", []string{}, "link", c.RouteURL("server.show", "server_uuid", s.uuid),
				"context", nil, "project", nil, "environment", nil))
		}
	}
	if filled[emptyZone] {
		zones = append(zones, emptyZoneCard())
	}
	links := slices.DeleteFunc(g.links, func(link inertia.Props) bool {
		return !shown[link.Get("source").(string)] || !shown[link.Get("target").(string)]
	})
	title, page, containers := "Servers", any(nil), any(nil)
	if single != nil {
		title, page, containers = single.name, c.RouteURL("server.show", "server_uuid", single.uuid), "/servers/"+single.uuid+"/canvas/containers"
	}
	return inertia.P("title", title, "title_link", page, "containers_endpoint", containers, "can_edit", edits, "can_move", false, "can_move_groups", edits,
		"can_move_zones", edits && single == nil, "layout", "server", "zones", zones, "nodes", nodes, "links", links, "positions", []string{}), nil
}

func serversGraph(c *canvasAPI) (*webauth.Response, error) {
	servers, err := c.servers("")
	if err != nil {
		return nil, err
	}
	payload, err := c.serverPayload(servers, nil)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, payload)
}

func serverGraph(c *canvasAPI) (*webauth.Response, error) {
	servers, err := c.servers(c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return canvasMissing(c.Context, "Server")
	}
	payload, err := c.serverPayload(servers, servers[0])
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, payload)
}

// deployments are the active deployments on the servers, or the last finished ones.
func (c *canvasAPI) deployments(servers []int64, active bool) (rows []inertia.Props, running map[string]inertia.Props, err error) {
	where, order := `NOT IN`, `q.id DESC LIMIT 8`
	if active {
		where, order = `IN`, `q.status,q.id`
	}
	seen := map[string]bool{}
	running = map[string]inertia.Props{}
	err = webshell.Rows(c.Context, `SELECT q.deployment_uuid,q.application_id::text,q.application_name,q.status,q.deployment_url,COALESCE(q.pull_request_id,0),q.server_name,q.created_at,q.finished_at,
 a.uuid,p.uuid,e.uuid FROM application_deployment_queues q LEFT JOIN applications a ON a.id::text=q.application_id::text AND a.deleted_at IS NULL
 LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN projects p ON p.id=e.project_id
 WHERE q.server_id=ANY($1) AND q.status `+where+` ('in_progress','queued') ORDER BY `+order, func(found *sql.Rows) error {
		var uuid, application, status string
		var name, link, server, app, project, environment *string
		var pull int64
		var created, finished sql.NullTime
		if err := found.Scan(&uuid, &application, &name, &status, &link, &pull, &server, &created, &finished, &app, &project, &environment); err != nil {
			return err
		}
		if app != nil && (project == nil || environment == nil || !c.access.Allows("read", *project, *environment, *app)) {
			app = nil
		}
		var request any
		if pull != 0 {
			request = pull
		}
		summary := inertia.P("status", status, "link", link, "pull_request_id", request)
		if app != nil && !seen[application] {
			seen[application], running[*app] = true, summary
		}
		rows = append(rows, append(inertia.P("id", uuid, "application", app, "name", name, "server", server, "created_at", iso(created), "finished_at", iso(finished)), summary...))
		return nil
	}, servers)
	return rows, running, err
}

func iso(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format("2006-01-02T15:04:05-07:00")
}

// dashboardGraph is the canvas of the servers with the deployments.
func dashboardGraph(c *canvasAPI) (*webauth.Response, error) {
	servers, err := c.servers("")
	if err != nil {
		return nil, err
	}
	payload, err := c.serverPayload(servers, nil)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, s := range servers {
		ids = append(ids, s.id)
	}
	active, running, err := c.deployments(ids, true)
	if err != nil {
		return nil, err
	}
	recent, _, err := c.deployments(ids, false)
	if err != nil {
		return nil, err
	}
	nodes := payload.Get("nodes").([]inertia.Props)
	for i, node := range nodes {
		if deployment, ok := running[node.Get("id").(string)]; ok && node.Get("type") == "application" {
			nodes[i] = node.With("deployment", deployment)
		}
	}
	return c.JSON(http.StatusOK, payload.With("title", "Dashboard").With("title_link", c.RouteURL("dashboard")).With("nodes", nodes).
		With("deployments", append(append([]inertia.Props{}, active...), recent...)))
}

func (c *canvasAPI) server() (*webservers.Server, *webauth.Response, error) {
	s, err := webservers.Find(c.Context, c.Params["uuid"])
	if isMissing(err) {
		response, err := canvasMissing(c.Context, "Server")
		return nil, response, err
	}
	return s, nil, err
}

// serverContainers lists the containers that Coolify does not manage. A server that does not answer has none.
func serverContainers(c *canvasAPI) (*webauth.Response, error) {
	s, missing, err := c.server()
	if s == nil {
		return missing, err
	}
	nodes := []inertia.Props{}
	containers, _ := s.UnmanagedContainers(c.Context)
	page := c.RouteURL("server.resources", "server_uuid", s.UUID)
	for _, container := range containers {
		text := func(field string) string { return apiwrite.String(container.Get(field)) }
		if apiwrite.Blank(container.Get("ID")) {
			continue
		}
		status := text("State")
		if !container.Has("State") {
			status = "unknown"
		}
		for _, health := range []string{"healthy", "unhealthy"} {
			if strings.Contains(text("Status"), "("+health+")") {
				status = strings.TrimPrefix(status+":"+health, ":")
				break
			}
		}
		nodes = append(nodes, inertia.P("id", "container:"+text("ID"), "type", "container", "name", text("Names"), "status", status, "zone", s.UUID, "extra_zones", []string{},
			"urls", []string{}, "subtitle", text("Image"), "children", []string{}, "link", page, "context", "Unmanaged containers", "context_link", page))
	}
	slices.SortStableFunc(nodes, func(a, b inertia.Props) int {
		return application.CompareNaturalCase(a.Get("name").(string), b.Get("name").(string))
	})
	return c.JSON(http.StatusOK, inertia.P("nodes", nodes))
}

func serverUsage(c *canvasAPI) (*webauth.Response, error) {
	s, missing, err := c.server()
	if s == nil {
		return missing, err
	}
	usage := any(inertia.P("cpu", nil, "memory", nil, "disk", nil))
	if s.Is("is_metrics_enabled") {
		if usage, err = s.CanvasUsage(c.Context); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, usage)
}
