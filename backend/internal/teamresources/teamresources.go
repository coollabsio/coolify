// Package teamresources lists the applications, services and databases of a team, with their status and their logos.
package teamresources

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
	"app/internal/logos"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webshell"
)

// Tables are the tables in the order of ServerCanvas::loadResources().
var Tables = []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls",
	"standalone_mariadbs", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites"}

// Resource is an application, a service or a database of a team, with its place.
type Resource struct {
	ID, ProjectID, EnvironmentID int64
	Table, UUID, Name            string
	Project, ProjectName         string
	Environment, EnvironmentName string
	// managed means that a coolify.json manages the resource, so nobody can change it here.
	managed bool
	// Server is the main server, or nil. host is the server of the destination when a service has no server of its own.
	Server, Host *int64
}

func (r *Resource) Context() string { return r.ProjectName + " / " + r.EnvironmentName }

// Kind is the type of the record in apiwrite.
func (r *Resource) Kind() string { return RecordKind(r.Table) }

func RecordKind(table string) string {
	switch table {
	case "standalone_redis":
		return table
	case "standalone_dragonflies":
		return "standalone_dragonfly"
	}
	return strings.TrimSuffix(table, "s")
}

func (r *Resource) CanUpdate(access *webauth.Access) bool {
	return !r.managed && access.Allows("write", r.Project, r.Environment, r.UUID)
}

// List lists the resources of a team that the user can see, by their name.
func List(c *webauth.Context, team int64, access *webauth.Access) ([]*Resource, error) {
	selects := make([]sqltext.SQL, len(Tables))
	for i, table := range Tables {
		key := sqltext.SQL("r.config_key")
		if table == "standalone_influxdbs" {
			key = "NULL::text"
		}
		server := sqltext.SQL(`CASE r.destination_type WHEN 'App\Models\StandaloneDocker' THEN (SELECT d.server_id FROM standalone_dockers d WHERE d.id=r.destination_id)
 WHEN 'App\Models\SwarmDocker' THEN (SELECT d.server_id FROM swarm_dockers d WHERE d.id=r.destination_id) END`)
		live := func(server sqltext.SQL) sqltext.SQL {
			return "(SELECT s.id FROM servers s WHERE s.id=" + server + " AND s.deleted_at IS NULL)"
		}
		host := live(server)
		if table == "services" {
			server = "r.server_id"
			host = "COALESCE(" + live(server) + "," + host + ")"
		}
		selects[i] = `SELECT '` + sqltext.Name(table) + `' AS source,r.id,r.uuid,COALESCE(r.name,'') AS name,p.id AS project_id,p.uuid AS project,p.name AS project_name,
 e.id AS environment_id,e.uuid AS environment,e.name AS environment_name,` + key + ` IS NOT NULL AND EXISTS(SELECT 1 FROM environment_config_links l
 WHERE l.environment_id=e.id AND l.suspended_at IS NULL) AS managed,` + live(server) + ` AS server,` + host + ` AS host
 FROM ` + sqltext.Name(table) + ` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND r.deleted_at IS NULL`
	}
	var out []*Resource
	err := webshell.Rows(c, sqltext.Join(selects, " UNION ALL "), func(rows *sql.Rows) error {
		r := &Resource{}
		if err := rows.Scan(&r.Table, &r.ID, &r.UUID, &r.Name, &r.ProjectID, &r.Project, &r.ProjectName, &r.EnvironmentID, &r.Environment, &r.EnvironmentName, &r.managed, &r.Server, &r.Host); err != nil {
			return err
		}
		if access.Allows("read", r.Project, r.Environment, r.UUID) {
			out = append(out, r)
		}
		return nil
	}, team)
	slices.SortStableFunc(out, func(a, b *Resource) int {
		return cmp.Or(slices.Index(Tables, a.Table)-slices.Index(Tables, b.Table), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(out, func(a, b *Resource) int {
		return phpvalue.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, err
}

// Key names the resource in a polymorphic relation.
func (r *Resource) Key() string {
	return `App\Models\` + Models[r.Table] + "#" + strconv.FormatInt(r.ID, 10)
}

// FindPlace is a resource of the team by its UUID, or nil.
func FindPlace(c *webauth.Context, u *apiwrite.Unit, team int64, uuid string) (*webplace.Place, error) {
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

// Key is the key of a resource from the columns of a polymorphic relation.
func Key(model string, id int64) string { return model + "#" + strconv.FormatInt(id, 10) }

func ByKey(resources []*Resource) map[string]*Resource {
	out := map[string]*Resource{}
	for _, r := range resources {
		out[r.Key()] = r
	}
	return out
}

// Params are the route parameters of a page of the resource.
func (r *Resource) Params() []string {
	name := "database_uuid"
	switch r.Table {
	case "applications":
		name = "application_uuid"
	case "services":
		name = "service_uuid"
	}
	return []string{"project_uuid", r.Project, "environment_uuid", r.Environment, name, r.UUID}
}

// Page is the route of the page suffix of the resource, for example project.service.vulnerabilities.
func (r *Resource) Page(suffix string) string {
	switch r.Table {
	case "applications":
		return "project.application." + suffix
	case "services":
		return "project.service." + suffix
	}
	return "project.database." + suffix
}

func (r *Resource) Icon() string {
	switch r.Table {
	case "applications":
		return "browser-code"
	case "services":
		return "layers"
	}
	return "database"
}

// Logos gives resource_logo() of each resource by its key. A resource without a logo has nil.
func Logos(c *webauth.Context, resources []*Resource) (map[string]any, error) {
	out, byTable := map[string]any{}, map[string][]*Resource{}
	for _, r := range resources {
		byTable[r.Table] = append(byTable[r.Table], r)
	}
	var catalog []composestore.Entry
	for table, group := range byTable {
		if table != "applications" && table != "services" {
			for _, r := range group {
				out[r.Key()] = logos.File(c, logos.Databases[table].Name, logos.Databases[table].Dark, nil)
			}
			continue
		}
		wanted, keys := []int64{}, map[int64]string{}
		for _, r := range group {
			wanted, keys[r.ID] = append(wanted, r.ID), r.Key()
		}
		rows, err := Rows(c, sqltext.Name(table), "r.id=ANY($1)", wanted)
		if err == nil && table == "services" && catalog == nil {
			catalog, err = logos.Templates(c)
		}
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if table == "services" {
				out[keys[r.ID]] = logos.Service(c, catalog, r.ServiceType, r.Name)
				continue
			}
			if r.Domains != nil {
				r.Logo.Domains = *r.Domains
			}
			out[keys[r.ID]] = logos.Application(c, r.Logo)
		}
	}
	return out, nil
}

func (r *Resource) Authorize(c *apiwrite.Call, ability string) (*apiwrite.Resource, error) {
	record, err := c.Find(r.Kind(), r.UUID)
	if err != nil {
		return nil, err
	}
	return record, c.Authorize(ability, record)
}
