package main

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webshell"
)

// canvasTables are the tables in the order of ServerCanvas::loadResources().
var canvasTables = []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls",
	"standalone_mariadbs", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites"}

// teamResource is an application, a service or a database of a team, with its place.
type teamResource struct {
	id, projectID, environmentID int64
	table, uuid, name            string
	project, projectName         string
	environment, environmentName string
	// managed means that a coolify.json manages the resource, so nobody can change it here.
	managed bool
	// server is the main server, or nil. host is the server of the destination when a service has no server of its own.
	server, host *int64
}

func (r *teamResource) context() string { return r.projectName + " / " + r.environmentName }

// kind is the type of the record in apiwrite.
func (r *teamResource) kind() string { return recordKind(r.table) }

func recordKind(table string) string {
	switch table {
	case "standalone_redis":
		return table
	case "standalone_dragonflies":
		return "standalone_dragonfly"
	}
	return strings.TrimSuffix(table, "s")
}

func (r *teamResource) canUpdate(access *webauth.Access) bool {
	return !r.managed && access.Allows("write", r.project, r.environment, r.uuid)
}

// teamResources lists the resources of a team that the user can see, by their name.
func teamResources(c *webauth.Context, team int64, access *webauth.Access) ([]*teamResource, error) {
	selects := make([]string, len(canvasTables))
	for i, table := range canvasTables {
		key := "r.config_key"
		if table == "standalone_influxdbs" {
			key = "NULL::text"
		}
		server := `CASE r.destination_type WHEN 'App\Models\StandaloneDocker' THEN (SELECT d.server_id FROM standalone_dockers d WHERE d.id=r.destination_id)
 WHEN 'App\Models\SwarmDocker' THEN (SELECT d.server_id FROM swarm_dockers d WHERE d.id=r.destination_id) END`
		live := func(server string) string {
			return "(SELECT s.id FROM servers s WHERE s.id=" + server + " AND s.deleted_at IS NULL)"
		}
		host := live(server)
		if table == "services" {
			server = "r.server_id"
			host = "COALESCE(" + live(server) + "," + host + ")"
		}
		selects[i] = `SELECT '` + table + `' AS source,r.id,r.uuid,COALESCE(r.name,'') AS name,p.id AS project_id,p.uuid AS project,p.name AS project_name,
 e.id AS environment_id,e.uuid AS environment,e.name AS environment_name,` + key + ` IS NOT NULL AND EXISTS(SELECT 1 FROM environment_config_links l
 WHERE l.environment_id=e.id AND l.suspended_at IS NULL) AS managed,` + live(server) + ` AS server,` + host + ` AS host
 FROM ` + table + ` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND r.deleted_at IS NULL`
	}
	var out []*teamResource
	err := webshell.Rows(c, strings.Join(selects, " UNION ALL "), func(rows *sql.Rows) error {
		r := &teamResource{}
		if err := rows.Scan(&r.table, &r.id, &r.uuid, &r.name, &r.projectID, &r.project, &r.projectName, &r.environmentID, &r.environment, &r.environmentName, &r.managed, &r.server, &r.host); err != nil {
			return err
		}
		if access.Allows("read", r.project, r.environment, r.uuid) {
			out = append(out, r)
		}
		return nil
	}, team)
	slices.SortStableFunc(out, func(a, b *teamResource) int {
		return cmp.Or(slices.Index(canvasTables, a.table)-slices.Index(canvasTables, b.table), cmp.Compare(a.id, b.id))
	})
	slices.SortStableFunc(out, func(a, b *teamResource) int {
		return phpvalue.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return out, err
}

// key names the resource in a polymorphic relation.
func (r *teamResource) key() string {
	return `App\Models\` + resourceModels[r.table] + "#" + strconv.FormatInt(r.id, 10)
}

// teamPlace is a resource of the team by its UUID, or nil.
func teamPlace(c *webauth.Context, u *apiwrite.Unit, team int64, uuid string) (*webplace.Place, error) {
	if uuid == "" {
		return nil, nil
	}
	for _, kind := range []string{"application", "service", "database"} {
		place, err := webplace.FromUUID(c, u, kind, uuid)
		var abort *webauth.Abort
		if errors.As(err, &abort) && abort.Status == http.StatusNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		if place.Team == team {
			return place, nil
		}
	}
	return nil, nil
}

// modelOf is the key of a resource from the columns of a polymorphic relation.
func modelOf(model string, id int64) string { return model + "#" + strconv.FormatInt(id, 10) }

func byKey(resources []*teamResource) map[string]*teamResource {
	out := map[string]*teamResource{}
	for _, r := range resources {
		out[r.key()] = r
	}
	return out
}

// params are the route parameters of a page of the resource.
func (r *teamResource) params() []string {
	name := "database_uuid"
	switch r.table {
	case "applications":
		name = "application_uuid"
	case "services":
		name = "service_uuid"
	}
	return []string{"project_uuid", r.project, "environment_uuid", r.environment, name, r.uuid}
}

// page is the route of the page suffix of the resource, for example project.service.vulnerabilities.
func (r *teamResource) page(suffix string) string {
	switch r.table {
	case "applications":
		return "project.application." + suffix
	case "services":
		return "project.service." + suffix
	}
	return "project.database." + suffix
}

func (r *teamResource) icon() string {
	switch r.table {
	case "applications":
		return "browser-code"
	case "services":
		return "layers"
	}
	return "database"
}

// logos gives resource_logo() of each resource by its key. A resource without a logo has nil.
func logos(c *webauth.Context, resources []*teamResource) (map[string]any, error) {
	out, byTable := map[string]any{}, map[string][]*teamResource{}
	for _, r := range resources {
		byTable[r.table] = append(byTable[r.table], r)
	}
	var catalog []composestore.Entry
	for table, group := range byTable {
		if table != "applications" && table != "services" {
			for _, r := range group {
				out[r.key()] = fileLogo(c, databaseLogos[table].name, databaseLogos[table].dark, nil)
			}
			continue
		}
		wanted, keys := []int64{}, map[int64]string{}
		for _, r := range group {
			wanted, keys[r.id] = append(wanted, r.id), r.key()
		}
		rows, err := listWhere(c, table, "r.id=ANY($1)", wanted)
		if err == nil && table == "services" && catalog == nil {
			catalog, err = templates(c)
		}
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if table == "services" {
				out[keys[r.id]] = serviceLogo(c, catalog, r.serviceType, r.name)
				continue
			}
			if r.domains != nil {
				r.logo.domains = *r.domains
			}
			out[keys[r.id]] = applicationLogo(c, r.logo)
		}
	}
	return out, nil
}
