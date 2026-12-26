package canvas

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"app/internal/apiwrite"
	composephp "app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/teamresources"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
)

// emptyZone is the zone of the placeholder cards of environments without resources.
const emptyZone = "empty"

// canvasAPI is a request of a canvas for its own data. The team is the one of the token, not of the session.
type canvasAPI struct {
	*webauth.Context
	access    *webauth.Access
	sensitive bool
}

// card is one resource of a canvas with its attributes in the reply.
type card struct {
	*teamresources.Resource
	props inertia.Props
	zone  string // empty without a server
	extra []string
}

type graph struct {
	cards []*card
	zones []inertia.Props
	links []inertia.Props // with the UUIDs of the resources in source and target
}

var cardEngines = map[string][2]string{
	"standalone_postgresqls": {"postgresql", "PostgreSQL"}, "standalone_redis": {"redis", "Redis / Valkey"}, "standalone_mongodbs": {"mongodb", "MongoDB"},
	"standalone_mysqls": {"mysql", "MySQL"}, "standalone_mariadbs": {"mariadb", "MariaDB"}, "standalone_keydbs": {"keydb", "KeyDB"},
	"standalone_dragonflies": {"dragonfly", "Dragonfly"}, "standalone_clickhouses": {"clickhouse", "ClickHouse"},
	"standalone_influxdbs": {"influxdb", "InfluxDB"}, "standalone_sqlites": {"sqlite", "SQLite"},
}

var buildPacks = map[string]string{"nixpacks": "Nixpacks", "railpack": "Railpack", "static": "Static", "dockerfile": "Dockerfile",
	"dockercompose": "Docker Compose", "dockerimage": "Docker Image"}

// CanvasRead registers a GET route of canvas/api whose data only the canvas uses.
func CanvasRead(app *webauth.App, route string, page func(*canvasAPI) (*webauth.Response, error)) {
	app.Handle("GET canvas/api/"+route, func(c *webauth.Context) (*webauth.Response, error) {
		c.Team = c.TokenTeam()
		access, err := c.AccessTo(c.Team.ID)
		if err != nil {
			return nil, err
		}
		return page(&canvasAPI{c, access, c.Token.Sensitive})
	})
}

func canvasMissing(c *webauth.Context, label string) (*webauth.Response, error) {
	return c.JSON(404, inertia.P("message", label+" not found."))
}

// resources lists the resources in the order of ServerCanvas::loadResources(). nil environments mean the whole team.
func (c *canvasAPI) resources(environments []int64) ([]*teamresources.Resource, error) {
	all, err := teamresources.List(c.Context, c.Team.ID, c.access)
	slices.SortFunc(all, func(a, b *teamresources.Resource) int {
		return cmp.Or(slices.Index(teamresources.Tables, a.Table)-slices.Index(teamresources.Tables, b.Table), cmp.Compare(a.ID, b.ID))
	})
	if environments != nil {
		all = slices.DeleteFunc(all, func(r *teamresources.Resource) bool { return !slices.Contains(environments, r.EnvironmentID) })
	}
	return all, err
}

// graph is EnvironmentCanvas::graph() with the links of the environments of the resources.
func (c *canvasAPI) graph(resources []*teamresources.Resource) (*graph, error) {
	out := &graph{cards: []*card{}, zones: []inertia.Props{}, links: []inertia.Props{}}
	markers, err := vulnerabilities.Markers(c.R, c.App.DB, c.Team.ID, "")
	if err != nil {
		return nil, err
	}
	pictures, err := teamresources.Logos(c.Context, resources)
	if err != nil {
		return nil, err
	}
	byTable, environments := map[string][]int64{}, []int64{}
	for _, r := range resources {
		byTable[r.Table] = append(byTable[r.Table], r.ID)
		if !slices.Contains(environments, r.EnvironmentID) {
			environments = append(environments, r.EnvironmentID)
		}
	}
	details := map[string]*cardDetails{}
	for table, ids := range byTable {
		if err := c.details(table, ids, details); err != nil {
			return nil, err
		}
	}
	saved := map[int64]*apiwrite.Map{}
	if err := webshell.Rows(c.Context, `SELECT id,canvas_positions FROM environments WHERE id=ANY($1)`, func(rows *sql.Rows) error {
		var id int64
		var raw []byte
		err := rows.Scan(&id, &raw)
		saved[id] = positionsOf(raw)
		return err
	}, environments); err != nil {
		return nil, err
	}
	servers, byID, err := []int64{}, map[string]*teamresources.Resource{}, error(nil)
	for _, r := range resources {
		byID[r.Key()] = r
		if r.Host != nil && !slices.Contains(servers, *r.Host) {
			servers = append(servers, *r.Host)
		}
		for _, id := range details[r.Key()].servers {
			if !slices.Contains(servers, id) {
				servers = append(servers, id)
			}
		}
	}
	zones, err := c.zones(servers)
	if err != nil {
		return nil, err
	}
	uuid := func(server int64) string {
		if zone, ok := zones[server]; ok {
			return zone.Get("id").(string)
		}
		return ""
	}
	for _, id := range servers {
		if zone, ok := zones[id]; ok {
			out.zones = append(out.zones, zone)
		}
	}
	for _, r := range resources {
		d := details[r.Key()]
		node := &card{Resource: r, extra: []string{}}
		if r.Host != nil {
			node.zone = uuid(*r.Host)
		}
		for _, id := range d.servers {
			if other := uuid(id); other != "" && other != node.zone && !slices.Contains(node.extra, other) {
				node.extra = append(node.extra, other)
			}
		}
		var security, kind any
		if marker, ok := markers[r.UUID]; ok {
			security = marker
		}
		if d.kind != nil {
			kind = *d.kind
		}
		types := map[string]string{"applications": "application", "services": "service"}
		node.props = inertia.P("id", r.UUID, "type", cmp.Or(types[r.Table], "database"), "name", r.Name, "status", d.status,
			"zone", nullable(node.zone), "extra_zones", node.extra, "urls", d.urls, "kind", kind, "subtitle", subtitle(d.subtitle...), "children", d.children,
			"link", c.RouteURL(r.Page("configuration"), r.Params()...), "logo", pictures[r.Key()], "security", security, "saved", positionIn(saved[r.EnvironmentID], r.UUID))
		out.cards = append(out.cards, node)
	}
	return out, webshell.Rows(c.Context, `SELECT uuid,source_type,source_id,target_type,target_id,label FROM resource_links WHERE environment_id=ANY($1) ORDER BY id`, func(rows *sql.Rows) error {
		var uuid, sourceType, targetType string
		var source, target int64
		var label *string
		if err := rows.Scan(&uuid, &sourceType, &source, &targetType, &target, &label); err != nil {
			return err
		}
		from, to := byID[teamresources.Key(sourceType, source)], byID[teamresources.Key(targetType, target)]
		if from != nil && to != nil {
			out.links = append(out.links, inertia.P("id", uuid, "source", from.UUID, "target", to.UUID, "label", label))
		}
		return nil
	}, environments)
}

// nodes are the cards of the reply.
func (g *graph) nodes() []inertia.Props {
	out := []inertia.Props{}
	for _, node := range g.cards {
		out = append(out, node.props)
	}
	return out
}

// owned adds the project and the environment of the card, which the canvas groups and filters by.
func (n *card) owned(c *webauth.Context, context string) {
	n.props = n.props.With("context", context).
		With("context_link", c.RouteURL("project.resource.index", "project_uuid", n.Project, "environment_uuid", n.Environment)).
		With("project", inertia.P("uuid", n.Project, "name", n.ProjectName)).With("environment", inertia.P("uuid", n.Environment, "name", n.EnvironmentName))
}

// cardDetails are the columns that only one kind of resource has.
type cardDetails struct {
	status   string
	urls     []string
	kind     *string
	subtitle []string
	children []inertia.Props
	servers  []int64 // the additional servers of an application
}

func (c *canvasAPI) details(table string, ids []int64, out map[string]*cardDetails) error {
	key := func(id int64) string { return (&teamresources.Resource{Table: table, ID: id}).Key() }
	add := func(id int64) *cardDetails {
		d := &cardDetails{urls: []string{}, children: []inertia.Props{}}
		out[key(id)] = d
		return d
	}
	switch table {
	case "applications":
		others, err := teamresources.ApplicationStatuses(c.Context, ids)
		if err != nil {
			return err
		}
		if err := webshell.Rows(c.Context, `SELECT id,COALESCE(status,''),build_pack,COALESCE(docker_registry_image_name,''),COALESCE(docker_registry_image_tag,''),COALESCE(git_branch,''),COALESCE(fqdn,'')
 FROM applications WHERE id=ANY($1)`, func(rows *sql.Rows) error {
			var id int64
			var status, name, tag, branch, domains string
			var pack *string
			if err := rows.Scan(&id, &status, &pack, &name, &tag, &branch, &domains); err != nil {
				return err
			}
			d := add(id)
			d.status, d.urls, d.kind = teamresources.ReadableStatus(status), splitURLs(domains), pack
			if len(others[id]) > 0 {
				d.status = teamresources.CombinedStatus(status, others[id])
			}
			build := ""
			if pack != nil {
				build = *pack
			}
			detail := branch
			if build == "dockerimage" {
				parts := slices.DeleteFunc([]string{name, tag}, func(part string) bool { return !composephp.Truthy(part) })
				detail = strings.Join(parts, ":")
			}
			d.subtitle = []string{cmp.Or(buildPacks[build], apiwrite.Headline(build)), detail}
			return nil
		}, ids); err != nil {
			return err
		}
		return webshell.Rows(c.Context, `SELECT a.application_id,s.id FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL WHERE a.application_id=ANY($1) ORDER BY a.id`, func(rows *sql.Rows) error {
			var id, server int64
			err := rows.Scan(&id, &server)
			if d := out[key(id)]; d != nil {
				d.servers = append(d.servers, server)
			}
			return err
		}, ids)
	case "services":
		statuses, err := teamresources.ServiceStatuses(c.Context, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			add(id).status = statuses[id]
		}
		if err := webshell.Rows(c.Context, `SELECT service_id,kind,COALESCE(name,''),COALESCE(status,''),fqdn FROM (
 SELECT service_id,'application' AS kind,name,status,fqdn,id FROM service_applications WHERE service_id=ANY($1) AND deleted_at IS NULL
 UNION ALL SELECT service_id,'database',name,status,NULL,id FROM service_databases WHERE service_id=ANY($1) AND deleted_at IS NULL) p ORDER BY kind,id`, func(rows *sql.Rows) error {
			var id int64
			var kind, name, status string
			var domains *string
			if err := rows.Scan(&id, &kind, &name, &status, &domains); err != nil {
				return err
			}
			d := out[key(id)]
			d.children = append(d.children, inertia.P("name", name, "type", kind, "status", status))
			if domains != nil {
				for _, url := range splitURLs(*domains) {
					if !slices.Contains(d.urls, url) {
						d.urls = append(d.urls, url)
					}
				}
			}
			return nil
		}, ids); err != nil {
			return err
		}
		for _, id := range ids {
			d := out[key(id)]
			count := composephp.String(len(d.children)) + " containers"
			if len(d.children) == 1 {
				count = "1 container"
			}
			d.subtitle = []string{"Service", count}
		}
		return nil
	}
	engine := cardEngines[table]
	return webshell.Rows(c.Context, `SELECT id,COALESCE(status,''),COALESCE(image,'') FROM `+table+` WHERE id=ANY($1)`, func(rows *sql.Rows) error {
		var id int64
		var status, image string
		err := rows.Scan(&id, &status, &image)
		d := add(id)
		d.status, d.kind, d.subtitle = teamresources.ReadableStatus(status), &engine[0], []string{engine[1], image}
		return err
	}, ids)
}

// zones are the servers by ID.
func (c *canvasAPI) zones(ids []int64) (map[int64]inertia.Props, error) {
	out := map[int64]inertia.Props{}
	return out, webshell.Rows(c.Context, `SELECT s.id,s.uuid,s.name,s.ip,COALESCE(t.is_reachable,false),COALESCE(t.is_usable,false) FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id
 WHERE s.id=ANY($1) AND s.deleted_at IS NULL`, func(rows *sql.Rows) error {
		var id int64
		var uuid, name string
		var ip *string
		var reachable, usable bool
		err := rows.Scan(&id, &uuid, &name, &ip, &reachable, &usable)
		if !c.sensitive {
			ip = nil
		}
		out[id] = inertia.P("id", uuid, "name", name, "ip", ip, "is_reachable", reachable, "is_usable", usable, "link", c.RouteURL("server.show", "server_uuid", uuid))
		return err
	}, ids)
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func splitURLs(domains string) []string {
	out := []string{}
	for url := range strings.SplitSeq(domains, ",") {
		if url = phpvalue.Trim(url); composephp.Truthy(url) && !slices.Contains(out, url) {
			out = append(out, url)
		}
	}
	return out
}

func subtitle(parts ...string) string {
	shown := []string{}
	for _, part := range parts {
		if part = phpvalue.Trim(part); composephp.Truthy(part) {
			shown = append(shown, part)
		}
	}
	return strings.Join(shown, " · ")
}

// positionsOf reads a JSON column with positions by UUID.
func positionsOf(raw []byte) *apiwrite.Map {
	if len(raw) == 0 {
		return apiwrite.M()
	}
	decoded, _ := apiwrite.Decode(raw)
	return mapOf(decoded)
}

func mapOf(value any) *apiwrite.Map {
	if m, ok := value.(*apiwrite.Map); ok && m != nil {
		return m
	}
	return apiwrite.M()
}

// position is EnvironmentCanvas::zonePosition(): the saved place, or nil.
func position(value any) any {
	saved, ok := value.(*apiwrite.Map)
	if !ok || !isNumber(saved.Get("x")) || !isNumber(saved.Get("y")) {
		return nil
	}
	return apiwrite.M("x", apiwrite.Int(saved.Get("x")), "y", apiwrite.Int(saved.Get("y")))
}

func isNumber(value any) bool {
	if _, ok := value.(int64); ok {
		return true
	}
	return composephp.IsNumeric(value)
}

func positionIn(saved *apiwrite.Map, uuid string) any {
	if saved == nil {
		return nil
	}
	return position(saved.Get(uuid))
}

func storedPosition(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	decoded, _ := apiwrite.Decode(json.RawMessage(raw))
	return position(decoded)
}

// emptyCard stands for an environment without resources, or for a project without environments when environment is nil.
func (c *canvasAPI) emptyCard(p *places.Project, e *places.Environment, zone, context string, add bool) inertia.Props {
	out := func(id, name, text, link, page string, environment any) inertia.Props {
		return inertia.P("id", "empty:"+id, "type", "empty", "name", name, "subtitle", text, "status", nil, "zone", zone, "extra_zones", []string{}, "urls", []string{}, "children", []string{},
			"link", link, "context", context, "context_link", page, "project", inertia.P("uuid", p.UUID, "name", p.Name), "environment", environment)
	}
	if e == nil {
		page := c.RouteURL("project.show", "project_uuid", p.UUID)
		return out(p.UUID, "No environments yet", "Open to see this project", page, page, nil)
	}
	page := c.RouteURL("project.resource.index", "project_uuid", p.UUID, "environment_uuid", e.UUID)
	link, text := page, "Open to see this environment"
	if add {
		link, text = c.RouteURL("deploy-canvas")+"?project="+p.UUID+"&environment="+e.UUID, "Click to add a resource"
	}
	return out(e.UUID, "No resources yet", text, link, page, inertia.P("uuid", e.UUID, "name", e.Name))
}

// projectZones gives the zone with most cards of each project.
func projectZones(cards []*card) map[string]string {
	counts, order := map[string]map[string]int{}, map[string][]string{}
	for _, node := range cards {
		if !phpvalue.Filled(node.zone) {
			continue
		}
		if counts[node.Project] == nil {
			counts[node.Project] = map[string]int{}
		}
		if counts[node.Project][node.zone] == 0 {
			order[node.Project] = append(order[node.Project], node.zone)
		}
		counts[node.Project][node.zone]++
	}
	out := map[string]string{}
	for project, zones := range order {
		slices.SortStableFunc(zones, func(a, b string) int { return counts[project][b] - counts[project][a] })
		out[project] = zones[0]
	}
	return out
}

func emptyZoneCard() inertia.Props {
	return inertia.P("id", emptyZone, "name", "Empty environments", "icon", "service")
}

func (c *canvasAPI) environments(projects []int64, order string) ([]places.Environment, error) {
	out := []places.Environment{}
	err := webshell.Rows(c.Context, `SELECT e.id,e.project_id,e.uuid,e.name,e.description,p.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.id=ANY($1) ORDER BY `+order, func(rows *sql.Rows) error {
		var e places.Environment
		var project string
		err := rows.Scan(&e.ID, &e.ProjectID, &e.UUID, &e.Name, &e.Description, &project)
		if c.access.OpensEnvironment(project, e.UUID) {
			out = append(out, e)
		}
		return err
	}, projects)
	return out, err
}

func environmentIDs(environments []places.Environment) []int64 {
	out := []int64{}
	for _, e := range environments {
		out = append(out, e.ID)
	}
	return out
}
