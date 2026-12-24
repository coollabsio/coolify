package webserverops

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
)

// swarmDeprecation is config('deprecations.swarm').
const swarmDeprecation = "Docker Swarm is deprecated and will be removed in Coolify v5. Coolify v5 will be replacing Swarm with native Docker Compose replicas and our own scaling solution. Existing Swarm deployments will continue to work on v4 as-is. We do not recommend setting up new Swarm deployments for the time being."

type usableServer struct {
	id   int64
	name string
}

// usableServers is Server::isUsable()->get().
func usableServers(c *webauth.Context) ([]usableServer, error) {
	servers := []usableServer{}
	err := scan(c, `SELECT s.id,s.name FROM servers s WHERE s.team_id=$1 AND s.deleted_at IS NULL AND EXISTS(SELECT 1 FROM server_settings t WHERE t.server_id=s.id
 AND t.is_reachable AND t.is_usable AND NOT t.is_swarm_worker AND NOT t.force_disabled
 AND (t.server_role IN ('deployment','both') OR t.server_role IS NULL AND NOT t.is_build_server)) ORDER BY s.name`, func(rows *sql.Rows) error {
		var s usableServer
		err := rows.Scan(&s.id, &s.name)
		servers = append(servers, s)
		return err
	}, c.Team.ID)
	return servers, err
}

type destination struct {
	id, serverID                 int64
	uuid, name, network          string
	swarm                        bool
	server, serverIP, serverUUID string
}

// serverDestinations returns the destinations of servers in the order of the servers, standalone networks first.
func serverDestinations(c *webauth.Context, servers []int64) ([]destination, error) {
	out := []destination{}
	err := scan(c, `SELECT d.id,d.server_id,d.uuid,d.name,d.network,d.swarm,s.name FROM (
 SELECT id,server_id,uuid,name,network,false AS swarm FROM standalone_dockers UNION ALL SELECT id,server_id,uuid,name,network,true FROM swarm_dockers) d
 JOIN servers s ON s.id=d.server_id WHERE d.server_id=ANY($1) ORDER BY array_position($1,d.server_id),d.swarm,d.id`, func(rows *sql.Rows) error {
		var d destination
		err := rows.Scan(&d.id, &d.serverID, &d.uuid, &d.name, &d.network, &d.swarm, &d.server)
		out = append(out, d)
		return err
	}, servers)
	return out, err
}

func destinationIndex(c *webauth.Context) (*webauth.Response, error) { return destinationList(c, nil) }

// destinationList is DestinationController::index().
func destinationList(c *webauth.Context, failed inertia.Props) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	servers, err := usableServers(c)
	if err != nil {
		return nil, err
	}
	ids, options := []int64{}, []inertia.Props{}
	for _, s := range servers {
		ids = append(ids, s.id)
		options = append(options, inertia.P("value", strconv.FormatInt(s.id, 10), "label", s.name))
	}
	destinations, err := serverDestinations(c, ids)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, d := range destinations {
		rows = append(rows, inertia.P("uuid", d.uuid, "name", d.name, "server", d.server, "isSwarm", d.swarm, "url", c.Path("destination.show", "destination_uuid", d.uuid)))
	}
	var create any
	if len(servers) > 0 && access.Allows("write", "", "", "") {
		network, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		create = inertia.P("url", c.Path("destination.store"), "network", network, "servers", options)
	}
	props := inertia.P("title", "Destinations | Coolify", "destinations", rows, "create", create)
	if len(failed) > 0 {
		props = props.With("errors", failed)
	}
	return c.Render("Destination/Index", props)
}

// findDestination is find_destination_for_current_team(). It returns nil for a destination of another team.
func findDestination(c *webauth.Context) (*destination, error) {
	d := &destination{}
	err := c.App.DB.QueryRowContext(c, `SELECT d.id,d.server_id,d.uuid,d.name,d.network,d.swarm,s.name,s.ip,s.uuid FROM (
 SELECT id,server_id,uuid,name,network,false AS swarm FROM standalone_dockers UNION ALL SELECT id,server_id,uuid,name,network,true FROM swarm_dockers) d
 JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL AND s.team_id=$1 WHERE d.uuid=$2 ORDER BY d.swarm LIMIT 1`, c.Team.ID, c.Params["destination_uuid"]).
		Scan(&d.id, &d.serverID, &d.uuid, &d.name, &d.network, &d.swarm, &d.server, &d.serverIP, &d.serverUUID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// destinationLayout is DestinationShowController::layoutProps().
func destinationLayout(c *webauth.Context, d *destination, subtitle string) (inertia.Props, error) {
	navigate, err := wireNavigate(c)
	if err != nil {
		return nil, err
	}
	menu, search := []inertia.Props{}, []inertia.Props{}
	for _, item := range []struct{ label, route, icon string }{
		{"General", "destination.show", "settings"}, {"Resources", "destination.resources", "grid"}, {"Danger Zone", "destination.danger", "danger"},
	} {
		if d.swarm && item.route == "destination.resources" {
			continue
		}
		href := c.RouteURL(item.route, "destination_uuid", d.uuid)
		menu = append(menu, inertia.P("label", item.label, "href", href, "icon", item.icon, "active", c.Route.Name == item.route))
		search = append(search, inertia.P("label", item.label, "breadcrumb", "Destination", "search_text", item.label+" Destination", "href", href, "navigate", navigate))
	}
	return inertia.P("layout", inertia.P("name", d.name, "subtitle", subtitle, "menu", menu, "searchItems", search),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Destinations", "backTitle", "Back to Integrations", "name", d.name)}), nil
}

// wireNavigate tells whether wireNavigate() is on.
func wireNavigate(c *webauth.Context) (on bool, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT COALESCE(is_wire_navigate_enabled,true) FROM instance_settings WHERE id=0`).Scan(&on)
	return on, err
}

// destinationShow is DestinationShowController::show() for the pages General and Danger Zone.
func destinationShow(c *webauth.Context) (*webauth.Response, error) {
	d, err := findDestination(c)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return c.Redirect(c.Path("destination.index")), nil
	}
	subtitle, section, deprecation := "Docker network on "+d.server, "general", any(nil)
	if d.swarm {
		subtitle, deprecation = "Deprecated Docker Swarm network", swarmDeprecation
	}
	if c.Route.Name == "destination.danger" {
		section = "danger"
	}
	layout, err := destinationLayout(c, d, subtitle)
	if err != nil {
		return nil, err
	}
	admin := adminOf(c, c.Team.ID)
	props := append(inertia.P("title", d.name+" | Destination | Coolify"), layout...)
	return c.Render("Destination/Show", append(props, inertia.P("section", section,
		"destination", inertia.P("uuid", d.uuid, "name", d.name, "network", d.network, "serverIp", d.serverIP, "isStandalone", !d.swarm),
		"canUpdate", admin, "canDelete", admin, "swarmDeprecation", deprecation,
		"urls", inertia.P("update", c.Path("destination.update", "destination_uuid", d.uuid), "delete", c.Path("destination.destroy", "destination_uuid", d.uuid)))...))
}

// Tables of the resources of a network, in the order of the page.
var resourceTables = []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls",
	"standalone_mariadbs", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites"}

// destinationResources is DestinationShowController::resources().
func destinationResources(c *webauth.Context) (*webauth.Response, error) {
	d, err := findDestination(c)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return c.Redirect(c.Path("destination.index")), nil
	}
	if d.swarm {
		return c.Redirect(c.Path("destination.show", "destination_uuid", d.uuid)), nil
	}
	resources := []inertia.Props{}
	for _, table := range resourceTables {
		kind := "database"
		if table == "applications" || table == "services" {
			kind = strings.TrimSuffix(table, "s")
		}
		err := scan(c, `SELECT r.uuid,r.name,e.uuid,e.name,p.uuid,p.name FROM `+table+` r LEFT JOIN environments e ON e.id=r.environment_id LEFT JOIN projects p ON p.id=e.project_id
 WHERE r.destination_type='App\Models\StandaloneDocker' AND r.destination_id=$1 AND r.deleted_at IS NULL ORDER BY r.id`, func(rows *sql.Rows) error {
			var uuid, name string
			var environmentUUID, environment, projectUUID, project *string
			if err := rows.Scan(&uuid, &name, &environmentUUID, &environment, &projectUUID, &project); err != nil {
				return err
			}
			words, link := kind+" "+name, any(nil)
			for _, text := range []*string{project, environment} {
				if text != nil && *text != "" && *text != "0" {
					words += " " + *text
				}
			}
			if projectUUID != nil && environmentUUID != nil {
				link = c.RouteURL("project."+kind+".configuration", "project_uuid", *projectUUID, "environment_uuid", *environmentUUID, kind+"_uuid", uuid)
			}
			resources = append(resources, inertia.P("uuid", uuid, "type", kind, "name", name, "project", project, "environment", environment, "url", link, "search", lower(words)))
			return nil
		}, d.id)
		if err != nil {
			return nil, err
		}
	}
	layout, err := destinationLayout(c, d, "Applications, databases, and services on this network")
	if err != nil {
		return nil, err
	}
	props := append(inertia.P("title", d.name+" Resources | Coolify"), layout...)
	return c.Render("Destination/Resources", props.With("resources", resources))
}

// lower is strtolower(), which changes only ASCII letters.
func lower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}
