package mcp

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// query gives the rows of a statement in the order of its columns. A timestamp has the format of Carbon in JSON.
func (c *call) query(statement sqltext.SQL, args ...any) ([]any, error) {
	rows, err := c.s.DB.QueryContext(c.ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []any{}
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		item := m()
		for i, name := range columns {
			switch v := values[i].(type) {
			case time.Time:
				values[i] = apiwrite.JSONTime(v.UTC().Format("2006-01-02 15:04:05.999999"))
			case []byte:
				if values[i], err = apiwrite.Decode(v); err != nil {
					return nil, err
				}
			case int32:
				values[i] = int64(v)
			}
			item.Set(name, values[i])
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// one is the first row, or nil.
func (c *call) one(statement sqltext.SQL, args ...any) (fields, error) {
	rows, err := c.query(statement, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0].(fields), nil
}

func (c *call) count(statement sqltext.SQL, args ...any) (total int, err error) {
	err = c.s.DB.QueryRowContext(c.ctx, "SELECT count(*) FROM ("+statement+") counted", args...).Scan(&total)
	return total, err
}

// paged is a list tool that shows the rows of one statement.
func (c *call) paged(statement sqltext.SQL, extra fields, args ...any) (*response, error) {
	total, err := c.count(statement, args...)
	if err != nil {
		return nil, err
	}
	p := c.page()
	rows, err := c.query(statement+limit(p), args...)
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(rows, nil, c.pagination(p, total, extra)))
}

func limit(p page) sqltext.SQL {
	return " LIMIT " + sqltext.Int(p.size) + " OFFSET " + sqltext.Int(p.offset)
}

func (c *call) missing(label, uuid string) (*response, error) {
	return c.fail(label+" ["+uuid+"] not found.", "resource_uuid", uuid)
}

// uuidOf reads a required text argument.
func (c *call) uuidOf(name string) (value string, refused *response, err error) {
	value, ok := c.text(name)
	if !ok {
		refused, err = c.fail(name + " argument is required.")
	}
	return value, refused, err
}

// target reads the resource and uuid arguments, and finds the resource.
func (c *call) target(allowed ...string) (*row, *response, error) {
	kind, _ := c.args.Get("resource").(string)
	if !slices.Contains(allowed, kind) {
		refused, err := c.fail("resource must be one of: " + strings.Join(allowed, ", ") + ".")
		return nil, refused, err
	}
	return c.resource(kind)
}

// resource reads the uuid argument, and finds the resource.
func (c *call) resource(kind string) (*row, *response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return nil, refused, err
	}
	found, err := c.find(kind, uuid)
	if err == nil && found == nil {
		refused, err = c.missing(phpvalue.UCFirst(kind), uuid)
	}
	return found, refused, err
}

// serverFilter is visibleServers(), for the alias s and the parameters $1 and $2.
const serverFilter = "s.team_id=$1 AND s.deleted_at IS NULL AND ($2::text[] IS NULL OR s.uuid=ANY($2::text[]))"

func (c *call) serverUUIDs() any {
	if c.wholeTeam() {
		return nil
	}
	return append([]string{}, c.p.ServerGrants()...)
}

func (c *call) server(uuid string) (id int64, refused *response, err error) {
	err = c.s.DB.QueryRowContext(c.ctx, "SELECT s.id FROM servers s WHERE "+serverFilter+" AND s.uuid=$3", c.p.TeamID, c.serverUUIDs(), uuid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		refused, err = c.missing("Server", uuid)
	}
	return id, refused, err
}

func init() {
	register("get_current_team", "read", func(c *call) (*response, error) {
		team, err := c.one(`SELECT name,description,COALESCE(personal_team,false) AS personal_team,(SELECT count(*) FROM team_user u JOIN users x ON x.id=u.user_id WHERE u.team_id=t.id) AS member_count,
 is_mcp_server_enabled FROM teams t WHERE id=$1`, c.p.TeamID)
		if err != nil {
			return nil, err
		}
		return c.success(c.respond(team, nil, nil))
	})
	register("list_tags", "read", func(c *call) (*response, error) {
		return c.paged("SELECT uuid,name FROM tags WHERE team_id=$1 ORDER BY name", nil, c.p.TeamID)
	})
	register("list_team_members", "read", func(c *call) (*response, error) {
		return c.paged("SELECT u.name,u.email,m.role FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 ORDER BY u.name", nil, c.p.TeamID)
	})
	register("list_github_apps", "read", func(c *call) (*response, error) {
		return c.paged(`SELECT uuid,name,organization,api_url,html_url,is_system_wide,is_public,'github' AS type FROM github_apps
 WHERE team_id=$1 OR is_system_wide ORDER BY name`, nil, c.p.TeamID)
	})
	register("list_servers", "read", listServers)
	register("list_destinations", "read", listDestinations)
	register("get_destination", "read", getDestination)
	register("get_server_resources", "read", getServerResources)
	register("get_server_domains", "read", getServerDomains)
	register("list_projects", "read", listProjects)
	register("get_project", "read", getProject)
	register("list_service_applications", "read", listServiceParts("service_applications", "applications", ",fqdn"))
	register("list_service_databases", "read", listServiceParts("service_databases", "databases", ""))
	register("get_service_application", "read", getServicePart("application", "service_applications", "required_fqdn,", ""))
	register("get_service_database", "read", getServicePart("database", "service_databases", "public_port,is_public,", "custom_type,"))
	register("list_resource_tags", "read", func(c *call) (*response, error) {
		r, refused, err := c.target("application", "database", "service")
		if refused != nil || err != nil {
			return refused, err
		}
		tags, err := c.query(`SELECT t.uuid,t.name FROM tags t JOIN taggables g ON g.tag_id=t.id WHERE g.taggable_type=$1 AND g.taggable_id=$2
 AND (t.team_id=$3 OR t.team_id IS NULL) ORDER BY t.id`, morph(r.model), r.id, c.p.TeamID)
		if err != nil {
			return nil, err
		}
		return c.success(c.respond(m("resource", r.kind, "uuid", r.uuid, "tags", tags), nil, nil), "resource_uuid", r.uuid)
	})
	register("list_database_backups", "read", listDatabaseBackups)
	register("list_application_previews", "read", listPreviews)
}

func listServers(c *call) (*response, error) {
	var only any
	extra := m()
	switch v := c.args.Get("reachable").(type) {
	case nil:
	case bool:
		only = v
	default:
		text, _ := v.(string)
		switch strings.ToLower(text) {
		case "true", "1":
			only = true
		case "false", "0":
			only = false
		default:
			return c.fail("reachable must be true or false.")
		}
	}
	if only != nil {
		extra.Set("reachable", map[any]string{true: "true", false: "false"}[only])
	}
	return c.paged(`SELECT s.uuid,s.name,s.ip,x.is_reachable,x.is_usable FROM servers s LEFT JOIN server_settings x ON x.server_id=s.id
 WHERE `+serverFilter+` AND ($3::boolean IS NULL OR x.is_reachable=$3) ORDER BY s.name`, extra, c.p.TeamID, c.serverUUIDs(), only)
}

func listDestinations(c *call) (*response, error) {
	var server any
	extra := m()
	if value := c.args.Get("server_uuid"); value != nil {
		uuid, ok := c.text("server_uuid")
		if !ok {
			return c.fail("server_uuid must be a non-empty string.")
		}
		id, refused, err := c.server(uuid)
		if refused != nil || err != nil {
			return refused, err
		}
		server = id
		// array_filter() also drops "0".
		if uuid != "0" {
			extra.Set("server_uuid", uuid)
		}
	}
	const from = " AS type,s.uuid AS server_uuid FROM "
	const where = " d JOIN servers s ON s.id=d.server_id WHERE " + serverFilter + " AND ($3::bigint IS NULL OR s.id=$3)"
	return c.paged(`SELECT uuid,name,network,type,server_uuid FROM (SELECT 1 AS pos,d.id,d.uuid,d.name,d.network,'standalone'`+from+"standalone_dockers"+where+
		" UNION ALL SELECT 2,d.id,d.uuid,d.name,d.network,'swarm'"+from+"swarm_dockers"+where+") x ORDER BY pos,id", extra, c.p.TeamID, c.serverUUIDs(), server)
}

func getDestination(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	const rest = " d JOIN servers s ON s.id=d.server_id WHERE s.team_id=$1 AND s.deleted_at IS NULL AND d.uuid=$2"
	found, err := c.one(`SELECT uuid,name,network,type,server_uuid,created_at,updated_at FROM (
 SELECT 1 AS pos,d.uuid,d.name,d.network,'standalone' AS type,s.uuid AS server_uuid,d.created_at,d.updated_at FROM standalone_dockers`+rest+`
 UNION ALL SELECT 2,d.uuid,d.name,d.network,'swarm',s.uuid,d.created_at,d.updated_at FROM swarm_dockers`+rest+") x ORDER BY pos", c.p.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return c.missing("Destination", uuid)
	}
	return c.success(c.respond(found, nil, nil), "resource_uuid", uuid)
}

func getServerResources(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	if _, refused, err = c.server(uuid); refused != nil || err != nil {
		return refused, err
	}
	found, err := apiview.ServerResources(c.ctx, c.s.DB, c.p, uuid)
	if err != nil {
		return nil, err
	}
	resources := []any{}
	for _, r := range found {
		resources = append(resources, m("uuid", r.UUID, "name", r.Name, "type", r.Type, "status", r.Status, "created_at", phpvalue.Nullable(r.CreatedAt), "updated_at", phpvalue.Nullable(r.UpdatedAt)))
	}
	return c.success(c.respond(m("server_uuid", uuid, "resources", resources), nil, nil), "resource_uuid", uuid)
}

func getServerDomains(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	id, refused, err := c.server(uuid)
	if refused != nil || err != nil {
		return refused, err
	}
	apps, err := c.inventory([]string{"application"}, `r.destination_type='App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$3)
 OR r.destination_type='App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$3)`, "r.id", id)
	if err != nil {
		return nil, err
	}
	domains := []any{}
	for _, app := range apps {
		hosts := []any{}
		for _, fqdn := range strings.Split(phpvalue.OrEmpty(app.fqdn), ",") {
			if host := hostOf(fqdn); host != "" {
				hosts = append(hosts, host)
			}
		}
		if len(hosts) > 0 {
			domains = append(domains, m("resource_type", "application", "resource_uuid", app.uuid, "resource_name", phpvalue.Nullable(app.name), "domains", hosts))
		}
	}
	return c.success(c.respond(m("server_uuid", uuid, "domains", domains), nil, nil), "resource_uuid", uuid)
}

// hostOf is domainHostWithoutPort().
func hostOf(fqdn string) string {
	authority, _, _ := strings.Cut(strings.ReplaceAll(strings.ReplaceAll(fqdn, "http://", ""), "https://", ""), "/")
	if end := strings.Index(authority, "]"); strings.HasPrefix(authority, "[") && end > 0 {
		return authority[:end+1]
	}
	host, _, _ := strings.Cut(authority, ":")
	return host
}

// projects are the projects of the team that the client sees, in the order of their names.
func (c *call) projects() ([]fields, error) {
	rows, err := c.query("SELECT id,uuid,name,description FROM projects WHERE team_id=$1 ORDER BY name", c.p.TeamID)
	out := []fields{}
	for _, item := range rows {
		if project := item.(fields); c.sees(project.Get("uuid").(string), "", "") {
			out = append(out, project)
		}
	}
	return out, err
}

func listProjects(c *call) (*response, error) {
	all, err := c.projects()
	if err != nil {
		return nil, err
	}
	p := c.page()
	rows := []any{}
	for _, project := range slicePage(p, all) {
		rows = append(rows, m("uuid", project.Get("uuid"), "name", project.Get("name"), "description", project.Get("description")))
	}
	return c.success(c.respond(rows, nil, c.pagination(p, len(all), nil)))
}

func getProject(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	project, err := c.one("SELECT id,name,description FROM projects WHERE team_id=$1 AND uuid=$2", c.p.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	if project == nil || !c.sees(uuid, "", "") {
		return c.missing("Project", uuid)
	}
	rows, err := c.query("SELECT uuid,name FROM environments WHERE project_id=$1 ORDER BY name", project.Get("id"))
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(item any) bool { return !c.sees(uuid, item.(fields).Get("uuid").(string), "") })
	resources, err := c.inventory(allModels, "p.uuid=$3", "r.id", uuid)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, r := range resources {
		counts[r.kind]++
	}
	return c.success(c.respond(m("uuid", uuid, "name", project.Get("name"), "description", project.Get("description"), "environments", rows,
		"counts", m("applications", counts["application"], "services", counts["service"], "databases", counts["database"])), []any{
		suggest("get_project", m("uuid", uuid), "Project details"),
		suggest("list_applications", m("project_uuid", uuid), "Applications in project"),
		suggest("list_services", m("project_uuid", uuid), "Services in project"),
		suggest("list_databases", m("project_uuid", uuid), "Databases in project"),
	}, nil), "resource_uuid", uuid)
}

func listServiceParts(table sqltext.SQL, key string, extra sqltext.SQL) tool {
	return func(c *call) (*response, error) {
		service, refused, err := c.resource("service")
		if refused != nil || err != nil {
			return refused, err
		}
		parts, err := c.query("SELECT uuid,name,human_name,status"+extra+",image FROM "+table+" WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id", service.id)
		if err != nil {
			return nil, err
		}
		return c.success(c.respond(m("service_uuid", service.uuid, key, parts), nil, nil), "resource_uuid", service.uuid)
	}
}

// part finds an application or database of a service that the client sees.
func (c *call) part(table, columns sqltext.SQL, uuid, service string) (fields, error) {
	rows, err := c.query("SELECT "+columns+`,p.uuid AS p,e.uuid AS e,s.uuid AS s FROM `+table+` x JOIN services s ON s.id=x.service_id JOIN environments e ON e.id=s.environment_id
 JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND x.uuid=$2 AND ($3='' OR s.uuid=$3) AND x.deleted_at IS NULL AND s.deleted_at IS NULL ORDER BY x.name`, c.p.TeamID, uuid, service)
	for _, item := range rows {
		found := item.(fields)
		if c.sees(found.Get("p").(string), found.Get("e").(string), found.Get("s").(string)) {
			found.Delete("p", "e", "s")
			return found, nil
		}
	}
	return nil, err
}

func getServicePart(kind string, table, own, last sqltext.SQL) tool {
	fqdn := sqltext.SQL("x.fqdn")
	if kind == "database" {
		fqdn = "NULL::text AS fqdn"
	}
	columns := "x.uuid,s.uuid AS service_uuid,x.name,x.human_name,x.description,x.status," + fqdn + ",x.ports,x.exposes,x.image,exclude_from_status," + own +
		"x.is_log_drain_enabled,is_include_timestamps,is_gzip_enabled,is_stripprefix_enabled," + last +
		"to_char(x.last_online_at,'YYYY-MM-DD HH24:MI:SS') AS last_online_at,x.created_at,x.updated_at"
	return func(c *call) (*response, error) {
		service, refused, err := c.uuidOf("service_uuid")
		if refused != nil || err != nil {
			return refused, err
		}
		uuid, refused, err := c.uuidOf("uuid")
		if refused != nil || err != nil {
			return refused, err
		}
		found, err := c.part(table, columns, uuid, service)
		if err != nil {
			return nil, err
		}
		if found == nil {
			return c.missing("Service "+kind, uuid)
		}
		return c.success(c.respond(found, []any{
			suggest("get_logs", m("resource", "service_"+kind, "uuid", uuid, "parent_uuid", service), "Container logs"),
		}, nil), "resource_uuid", uuid)
	}
}

func listDatabaseBackups(c *call) (*response, error) {
	database, refused, err := c.resource("database")
	if refused != nil || err != nil {
		return refused, err
	}
	backups, err := c.query(`SELECT b.uuid,b.enabled,b.frequency,b.database_backup_retention_amount_locally,b.save_s3,s.uuid AS s3_storage_uuid,
 COALESCE((SELECT json_agg(x.uuid ORDER BY (x.id=b.s3_storage_id) IS NOT TRUE,x.name) FROM scheduled_database_backup_s3_storage l JOIN s3_storages x ON x.id=l.s3_storage_id
  WHERE l.scheduled_database_backup_id=b.id),CASE WHEN s.id IS NULL THEN '[]'::json ELSE json_build_array(s.uuid) END) AS s3_storage_uuids,b.created_at,b.updated_at
 FROM scheduled_database_backups b LEFT JOIN s3_storages s ON s.id=b.s3_storage_id
 WHERE b.team_id=$1 AND b.database_id=$2 AND b.database_type=$3 ORDER BY b.created_at DESC`, c.p.TeamID, database.id, morph(database.model))
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("database_uuid", database.uuid, "backups", backups), nil, nil), "resource_uuid", database.uuid)
}

func listPreviews(c *call) (*response, error) {
	app, refused, err := c.resource("application")
	if refused != nil || err != nil {
		return refused, err
	}
	const statement = `SELECT uuid,pull_request_id,pull_request_html_url,fqdn,status,git_type,docker_registry_image_tag,to_char(last_online_at,'YYYY-MM-DD HH24:MI:SS') AS last_online_at,
 created_at,updated_at FROM application_previews WHERE application_id=$1 AND deleted_at IS NULL ORDER BY pull_request_id DESC`
	total, err := c.count(statement, app.id)
	if err != nil {
		return nil, err
	}
	p := c.page()
	previews, err := c.query(statement+limit(p), app.id)
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("application_uuid", app.uuid, "previews", previews), []any{
		suggest("get_application", m("uuid", app.uuid), "Parent application"),
		suggest("list_deployments", m("application_uuid", app.uuid), "Deployments (includes PR deploys)"),
	}, c.pagination(p, total, m("uuid", app.uuid))), "resource_uuid", app.uuid)
}
