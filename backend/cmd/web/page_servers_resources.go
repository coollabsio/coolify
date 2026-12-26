package main

import (
	"database/sql"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webservers"
	"app/internal/webshell"
)

// serverResources is ServerResourcesController::show().
func serverResources(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if errors.As(err, new(*webauth.Abort)) {
		return c.Redirect(c.Path("server.index")), nil
	}
	if err != nil {
		return nil, err
	}
	link := func(name string) string { return c.Path(name, "server_uuid", s.UUID) }
	if opensCanvas(c, "server_resources") {
		return c.Redirect(link("server.canvas")), nil
	}
	rows, err := serverResourceRows(c, s)
	if err != nil {
		return nil, err
	}
	return webservers.Render(c, s, "server.resources", "Server/Resources", inertia.P("title", webshell.Limit(s.Name, 10)+" > Server Resources | Coolify",
		"resources", rows, "canUpdate", s.Admin(c),
		"urls", inertia.P("list", link("server.resources"), "canvas", link("server.canvas"), "unmanaged", link("server.resources.unmanaged"),
			"containerAction", link("server.resources.unmanaged.action"))))
}

// serverTables is the order of Server::definedResources().
var serverTables = []string{"applications", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites", "services"}

const onServer = `COALESCE(d.server_id,w.server_id)=$1`

// listOnServer is one kind of Server::definedResources(). An application on more than one server is after the others.
func listOnServer(c *webauth.Context, table string, server int64) ([]*listed, error) {
	switch table {
	case "services":
		return listWhere(c, table, "r.server_id=$1", server)
	case "standalone_postgresqls":
		return listWhere(c, table, onServer+" AND r.id<>0", server)
	case "applications":
		main, err := listWhere(c, table, onServer, server)
		if err != nil {
			return nil, err
		}
		more, err := listWhere(c, table, "r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)", server)
		return append(main, more...), err
	}
	return listWhere(c, table, onServer, server)
}

// place of a resource. The strings are nil when the environment or the project is gone.
type resourcePlace struct{ project, projectName, environment, environmentName *string }

func placesOf(c *webauth.Context, table string, ids []int64) (map[int64]resourcePlace, error) {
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

func orEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func serverResourceRows(c *webauth.Context, s *webservers.Server) ([]inertia.Props, error) {
	markers, err := vulnerabilities.Markers(c.R, c.App.DB, s.TeamID, "")
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, table := range serverTables {
		items, err := listOnServer(c, table, s.ID)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		places, err := placesOf(c, table, ids(items))
		if err != nil {
			return nil, err
		}
		var catalog []composestore.Entry
		var others map[int64][]string
		var services map[int64]string
		kind, route, icon := "standalone-"+strings.ToLower(strings.TrimPrefix(resourceModels[table], "Standalone")), "database", "database"
		switch table {
		case "applications":
			kind, route, icon = "application", "application", "browser-code"
			others, err = applicationStatuses(c, ids(items))
		case "services":
			kind, route, icon = "service", "service", "layers"
			if services, err = serviceStatuses(c, ids(items)); err == nil {
				catalog, err = templates(c)
			}
		}
		if err != nil {
			return nil, err
		}
		for _, r := range items {
			var restarts, logo, url, marker any
			switch table {
			case "applications":
				if len(others[r.id]) > 0 {
					r.status = combinedStatus(r.status, others[r.id])
				} else {
					r.status = readableStatus(r.status)
				}
				if strings.HasPrefix(r.status, "exited") && r.limitReached {
					restarts = max(r.restarts, r.maximum)
				}
				r.logo.domains = orEmpty(r.domains)
				logo = applicationLogo(c, r.logo)
			case "services":
				r.status = services[r.id]
				logo = serviceLogo(c, catalog, r.serviceType, r.name)
			default:
				r.status = readableStatus(r.status)
				logo = fileLogo(c, databaseLogos[table].name, databaseLogos[table].dark, nil)
			}
			if m, ok := markers[r.uuid]; ok {
				marker = m
			}
			p := places[r.id]
			if p.project != nil {
				url = c.URL(c.Path("project."+route+".configuration", "project_uuid", *p.project, "environment_uuid", *p.environment, route+"_uuid", r.uuid))
			}
			tone := "neutral"
			switch {
			case strings.Contains(r.status, "running"):
				tone = "success"
			case strings.Contains(r.status, "failed"), strings.Contains(r.status, "exited"):
				tone = "error"
			}
			out = append(out, inertia.P("key", kind+"-"+r.uuid, "name", r.name, "url", url, "project", orEmpty(p.projectName), "environment", orEmpty(p.environmentName),
				"type", kind, "typeLabel", apiwrite.Headline(kind), "status", r.status, "statusLabel", apiwrite.Headline(r.status), "statusType", tone,
				"restartLimitCount", restarts, "logo", logo, "icon", icon, "marker", marker))
		}
	}
	return out, nil
}
