// Package serverresources has the page with the resources of a server.
package serverresources

import (
	"database/sql"
	"errors"
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/phpvalue"
	"app/internal/resourcestatus"
	"app/internal/sqltext"
	"app/internal/teamresources"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Index is ServerResourcesController::show().
func Index(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if errors.As(err, new(*webauth.Abort)) {
		return c.Redirect(c.Path("server.index")), nil
	}
	if err != nil {
		return nil, err
	}
	link := func(name string) string { return c.Path(name, "server_uuid", s.UUID) }
	if canvasview.Opens(c, "server_resources") {
		return c.Redirect(link("server.canvas")), nil
	}
	rows, err := serverResourceRows(c, s)
	if err != nil {
		return nil, err
	}
	return servers.Render(c, s, "server.resources", "Server/Resources", inertia.P("title", phpvalue.Shorten(s.Name, 10)+" > Server Resources | Coolify",
		"resources", rows, "canUpdate", s.Admin(c),
		"urls", inertia.P("list", link("server.resources"), "canvas", link("server.canvas"), "unmanaged", link("server.resources.unmanaged"),
			"containerAction", link("server.resources.unmanaged.action"))))
}

// serverTables is the order of Server::definedResources().
var serverTables = []string{"applications", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites", "services"}

const onServer = `COALESCE(d.server_id,w.server_id)=$1`

// listOnServer is one kind of Server::definedResources(). An application on more than one server is after the others.
func listOnServer(c *webauth.Context, table sqltext.SQL, server int64) ([]*teamresources.Row, error) {
	switch table {
	case "services":
		return teamresources.Rows(c, table, "r.server_id=$1", server)
	case "standalone_postgresqls":
		return teamresources.Rows(c, table, onServer+" AND r.id<>0", server)
	case "applications":
		main, err := teamresources.Rows(c, table, onServer, server)
		if err != nil {
			return nil, err
		}
		more, err := teamresources.Rows(c, table, "r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)", server)
		return append(main, more...), err
	}
	return teamresources.Rows(c, table, onServer, server)
}

// place of a resource. The strings are nil when the environment or the project is gone.
type resourcePlace struct{ project, projectName, environment, environmentName *string }

func placesOf(c *webauth.Context, table sqltext.SQL, ids []int64) (map[int64]resourcePlace, error) {
	out := map[int64]resourcePlace{}
	return out, webshell.Rows(c, `SELECT r.id,p.uuid,p.name,e.uuid,e.name FROM `+table+` r LEFT JOIN environments e ON e.id=r.environment_id
 LEFT JOIN projects p ON p.id=e.project_id WHERE r.id=ANY($1)`, func(rows *sql.Rows) error {
		var id int64
		var p resourcePlace
		err := rows.Scan(&id, &p.project, &p.projectName, &p.environment, &p.environmentName)
		out[id] = p
		return err
	}, ids)
}

func serverResourceRows(c *webauth.Context, s *servers.Server) ([]inertia.Props, error) {
	markers, err := vulnerabilities.Markers(c.R, c.App.DB, s.TeamID, "")
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, table := range serverTables {
		items, err := listOnServer(c, sqltext.Name(table), s.ID)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		places, err := placesOf(c, sqltext.Name(table), teamresources.IDs(items))
		if err != nil {
			return nil, err
		}
		var catalog []composestore.Entry
		var others map[int64][]string
		var services map[int64]string
		kind, route, icon := "standalone-"+strings.ToLower(strings.TrimPrefix(teamresources.Models[table], "Standalone")), "database", "database"
		switch table {
		case "applications":
			kind, route, icon = "application", "application", "browser-code"
			others, err = teamresources.ApplicationStatuses(c, teamresources.IDs(items))
		case "services":
			kind, route, icon = "service", "service", "layers"
			if services, err = teamresources.ServiceStatuses(c, teamresources.IDs(items)); err == nil {
				catalog, err = logos.Templates(c)
			}
		}
		if err != nil {
			return nil, err
		}
		for _, r := range items {
			var restarts, logo, url, marker any
			switch table {
			case "applications":
				r.Status = resourcestatus.DestinationStatus(r.Status, others[r.ID])
				if strings.HasPrefix(r.Status, "exited") && r.LimitReached {
					restarts = max(r.Restarts, r.Maximum)
				}
				r.Logo.Domains = phpvalue.OrEmpty(r.Domains)
				logo = logos.Application(c, r.Logo)
			case "services":
				r.Status = services[r.ID]
				logo = logos.Service(c, catalog, r.ServiceType, r.Name)
			default:
				r.Status = resourcestatus.DestinationStatus(r.Status, nil)
				logo = logos.File(c, logos.Databases[table].Name, logos.Databases[table].Dark, nil)
			}
			if m, ok := markers[r.UUID]; ok {
				marker = m
			}
			p := places[r.ID]
			if p.project != nil {
				url = c.URL(c.Path("project."+route+".configuration", "project_uuid", *p.project, "environment_uuid", *p.environment, route+"_uuid", r.UUID))
			}
			tone := "neutral"
			switch {
			case strings.Contains(r.Status, "running") && strings.Contains(r.Status, "unhealthy"):
				tone = "warning"
			case strings.Contains(r.Status, "running"):
				tone = "success"
			case strings.Contains(r.Status, "failed"), strings.Contains(r.Status, "exited"):
				tone = "error"
			}
			out = append(out, inertia.P("key", kind+"-"+r.UUID, "name", r.Name, "url", url, "project", phpvalue.OrEmpty(p.projectName), "environment", phpvalue.OrEmpty(p.environmentName),
				"type", kind, "typeLabel", apiwrite.Headline(kind), "status", r.Status, "statusLabel", apiwrite.Headline(r.Status), "statusType", tone,
				"restartLimitCount", restarts, "logo", logo, "icon", icon, "marker", marker))
		}
	}
	return out, nil
}
