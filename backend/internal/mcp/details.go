package mcp

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/sqltext"
)

// visibleKeys are the attributes that a token with read:sensitive of a team admin also gets.
var visibleKeys = map[string][]string{
	"application": {
		"install_command", "build_command", "start_command", "pre_deployment_command", "post_deployment_command", "health_check_command", "health_check_response_text",
		"custom_docker_run_options", "custom_docker_build_options", "docker_compose_custom_start_command", "docker_compose_custom_build_command", "custom_nginx_configuration",
	},
	"service":  {"docker_compose_raw", "docker_compose"},
	"database": {"postgres_conf", "mysql_conf", "mariadb_conf", "mongo_conf", "redis_conf", "keydb_conf", "custom_docker_run_options"},
}

func init() {
	register("get_application", "read", func(c *call) (*response, error) { return c.detail("application", (*call).actionsForApplication) })
	register("get_database", "read", func(c *call) (*response, error) { return c.detail("database", (*call).actionsForDatabase) })
	register("get_service", "read", func(c *call) (*response, error) { return c.detail("service", (*call).actionsForService) })
	register("get_server", "read", getServer)
	register("list_env_keys", "read", listEnvKeys)
	register("list_shared_env_keys", "read", listSharedEnvKeys)
	register("list_storages", "read", listStorages)
	register("list_scheduled_tasks", "read", listTasks)
	register("list_scheduled_task_executions", "read", listTaskExecutions)
	register("list_backup_executions", "read", listBackupExecutions)
	register("list_service_templates", "read", listTemplates)
}

// apiObject reads the record from its API route, which hides what the token cannot read.
func (c *call) apiObject(path, uuid string) (fields, error) {
	result, refused := c.callAPI(http.MethodGet, path, m("uuid", uuid), nil)
	if refused != "" || result.status != http.StatusOK {
		return nil, fmt.Errorf("GET %s replied %d %s", path, result.status, refused)
	}
	return result.body, nil
}

func (c *call) detail(kind string, actions func(c *call, uuid, status string) []any) (*response, error) {
	found, refused, err := c.resource(kind)
	if refused != nil || err != nil {
		return refused, err
	}
	data, err := c.apiObject(kind+"s/{uuid}", found.uuid)
	if err != nil {
		return nil, err
	}
	// The route also gives relations, which this tool leaves out.
	data.Delete("settings", "destination", "server", "source", "environment", "applications", "databases", "tags", "additional_servers")
	return c.success(c.respond(scrub(data, visibleKeys[kind]...), actions(c, found.uuid, found.state()), nil), "resource_uuid", found.uuid)
}

var routeSettings = []string{"is_build_server", "patch_check_error", "patch_check_result", "ssh_host_key_fingerprints", "ssh_host_key_pending_fingerprints",
	"is_logdrain_axiom_enabled", "is_logdrain_cloudwatch_enabled", "is_logdrain_custom_enabled", "is_logdrain_newrelic_enabled",
	"logdrain_axiom_dataset_name", "logdrain_axiom_domain", "logdrain_cloudwatch_group", "logdrain_cloudwatch_region", "logdrain_cloudwatch_stream_prefix",
	"logdrain_custom_config", "logdrain_custom_config_parser", "logdrain_newrelic_base_uri"}

func getServer(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	id, refused, err := c.server(uuid)
	if refused != nil || err != nil {
		return refused, err
	}
	data, err := c.apiObject("servers/{uuid}", uuid)
	if err != nil {
		return nil, err
	}
	settings, err := c.one("SELECT is_reachable,is_usable,connection_timeout FROM server_settings WHERE server_id=$1", id)
	if err != nil {
		return nil, err
	}
	data = scrub(data).(fields)
	// The route also gives fields that it computes, and the old fields of log drains.
	data.Delete("unreachable_notification_sent")
	data.Child("settings").Delete(routeSettings...)
	for _, key := range []string{"is_reachable", "is_usable", "connection_timeout"} {
		data.Set(key, settings.Get(key))
	}
	return c.success(c.respond(data, []any{
		suggest("get_server", m("uuid", uuid), "Full details"),
		suggest("get_server_domains", m("uuid", uuid), "Domains on this server"),
		suggest("get_server_resources", m("uuid", uuid), "Resources on this server"),
		suggest("list_destinations", m("server_uuid", uuid), "Docker destinations"),
	}, nil), "resource_uuid", uuid)
}

func control(kind, action, uuid, hint string, more ...any) any {
	args := m("resource", kind, "action", action, "uuid", uuid)
	for i := 0; i < len(more); i += 2 {
		args.Set(more[i].(string), more[i+1])
	}
	return suggest("control", args, hint)
}

func (c *call) actionsForApplication(uuid, status string) []any {
	of := func() fields { return m("resource", "application", "uuid", uuid) }
	actions := []any{
		suggest("get_application", m("uuid", uuid), "Full details"),
		suggest("list_env_keys", of(), "Env key names (no values)"),
		suggest("list_deployments", m("application_uuid", uuid), "Deployment history"),
		suggest("list_application_previews", m("uuid", uuid), "PR preview deployments"),
		suggest("list_storages", of(), "Volumes / file mounts"),
		suggest("list_scheduled_tasks", of(), "Scheduled tasks"),
	}
	if strings.HasPrefix(strings.ToLower(status), "running") {
		return append(actions, suggest("get_logs", of(), "Live container logs (requires running)"),
			control("application", "restart", uuid, "Restart (needs deploy ability)"),
			control("application", "stop", uuid, "Stop (needs deploy + confirm)", "confirm", true))
	}
	return append(actions, suggest("deploy", m("uuid", uuid), "Deploy/start (needs deploy ability)"),
		control("application", "start", uuid, "Start (needs deploy ability)"))
}

func (c *call) actionsForDatabase(uuid, status string) []any {
	of := func() fields { return m("resource", "database", "uuid", uuid) }
	return append([]any{
		suggest("get_database", m("uuid", uuid), "Full details"),
		suggest("list_env_keys", of(), "Env key names (no values)"),
		suggest("list_database_backups", m("uuid", uuid), "Backup schedules"),
		suggest("list_storages", of(), "Volumes / file mounts"),
	}, startOrRestart("database", uuid, strings.HasPrefix(strings.ToLower(status), "running"))...)
}

func (c *call) actionsForService(uuid, status string) []any {
	of := func() fields { return m("resource", "service", "uuid", uuid) }
	return append([]any{
		suggest("get_service", m("uuid", uuid), "Full details"),
		suggest("list_service_applications", m("uuid", uuid), "Service applications"),
		suggest("list_service_databases", m("uuid", uuid), "Service databases"),
		suggest("list_env_keys", of(), "Env key names (no values)"),
		suggest("list_storages", of(), "Volumes / file mounts"),
		suggest("list_scheduled_tasks", of(), "Scheduled tasks"),
	}, startOrRestart("service", uuid, strings.Contains(strings.ToLower(status), "running"))...)
}

func startOrRestart(kind, uuid string, running bool) []any {
	if !running {
		return []any{control(kind, "start", uuid, "Start (needs deploy ability)")}
	}
	return []any{suggest("get_logs", m("resource", kind, "uuid", uuid), "Live logs if running"), control(kind, "restart", uuid, "Restart (needs deploy ability)")}
}

func listEnvKeys(c *call) (*response, error) {
	r, refused, err := c.target("application", "database", "service")
	if refused != nil || err != nil {
		return refused, err
	}
	keys, err := c.query(`SELECT uuid,key,COALESCE(is_preview,false) AS is_preview,COALESCE(is_literal,false) AS is_literal,COALESCE(is_multiline,false) AS is_multiline,
 COALESCE(is_runtime,true) AS is_runtime,COALESCE(is_buildtime,true) AS is_buildtime,COALESCE(is_shown_once,false) AS is_shown_once,comment,compose_services
 FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 ORDER BY `+map[bool]sqltext.SQL{true: "is_preview,", false: ""}[r.kind == "application"]+"id", morph(r.model), r.id)
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("resource", r.kind, "uuid", r.uuid, "keys", keys), nil, nil), "resource_uuid", r.uuid)
}

func listSharedEnvKeys(c *call) (*response, error) {
	scope, _ := c.args.Get("scope").(string)
	if scope != "project" && scope != "environment" {
		return c.fail("scope must be project or environment.")
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	var owner any
	if scope == "project" {
		project, err := c.one("SELECT id FROM projects WHERE team_id=$1 AND uuid=$2", c.p.TeamID, uuid)
		if err != nil {
			return nil, err
		}
		if project == nil || !c.sees(uuid, "", "") || !c.p.CanReadProject(uuid) {
			return c.missing("Project", uuid)
		}
		owner = project.Get("id")
	} else {
		within, _ := c.args.Get("project_uuid").(string)
		// The UUID wins, also over the name inside the given project.
		found, err := c.query(`SELECT e.id,e.uuid,p.uuid AS project FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1
 AND (e.uuid=$2 OR $3<>'' AND p.uuid=$3 AND e.name=$2) ORDER BY e.uuid=$2 DESC,e.id`, c.p.TeamID, uuid, within)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(found, func(item any) bool {
			e := item.(fields)
			return c.sees(e.Get("project").(string), e.Get("uuid").(string), "")
		})
		if i < 0 {
			return c.missing("Environment", uuid)
		}
		environment := found[i].(fields)
		if !c.p.CanReadEnvironment(environment.Get("project").(string), environment.Get("uuid").(string)) {
			return c.missing("Environment", uuid)
		}
		owner, uuid = environment.Get("id"), environment.Get("uuid").(string)
	}
	keys, err := c.query(`SELECT key,COALESCE(is_literal,false) AS is_literal,COALESCE(is_multiline,false) AS is_multiline,COALESCE(is_shown_once,false) AS is_shown_once,comment,type
 FROM shared_environment_variables WHERE team_id=$1 AND type=$2 AND `+sqltext.Name(scope)+"_id=$3 ORDER BY key", c.p.TeamID, scope, owner)
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("scope", scope, "uuid", uuid, "keys", keys), nil, nil), "resource_uuid", uuid)
}

func listStorages(c *call) (*response, error) {
	r, refused, err := c.target("application", "database", "service")
	if refused != nil || err != nil {
		return refused, err
	}
	persistent, files := []any{}, []any{}
	if r.kind == "service" {
		// The parts of a service have the storages.
		persistent, err = c.query(`SELECT v.uuid,v.name,v.mount_path,v.host_path,o.owner FROM local_persistent_volumes v JOIN (
 SELECT 1 AS pos,id,'App\Models\ServiceApplication' AS type,'service_application:'||uuid AS owner FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL
 UNION ALL SELECT 2,id,'App\Models\ServiceDatabase','service_database:'||uuid FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL) o
 ON o.type=v.resource_type AND o.id=v.resource_id ORDER BY o.pos,o.id,v.id`, r.id)
	} else {
		persistent, err = c.query("SELECT uuid,name,mount_path,host_path,NULL::boolean AS is_directory FROM local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2 ORDER BY id", morph(r.model), r.id)
		if err == nil {
			files, err = c.query("SELECT uuid,NULL::text AS name,mount_path,is_directory FROM local_file_volumes WHERE resource_type=$1 AND resource_id=$2 ORDER BY id", morph(r.model), r.id)
		}
	}
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("resource", r.kind, "uuid", r.uuid, "persistent_storages", persistent, "file_storages", files), nil, nil), "resource_uuid", r.uuid)
}

func listTasks(c *call) (*response, error) {
	r, refused, err := c.target("application", "service")
	if refused != nil || err != nil {
		return refused, err
	}
	sensitive := c.can("read:sensitive")
	columns := sqltext.SQL("uuid,name,enabled,frequency,container,timeout,use_shell,$3::boolean AS command_included")
	if sensitive {
		columns += ",command"
	}
	tasks, err := c.query("SELECT "+columns+" FROM scheduled_tasks WHERE team_id=$1 AND "+sqltext.Name(r.kind)+"_id=$2 ORDER BY created_at DESC", c.p.TeamID, r.id, sensitive)
	if err != nil {
		return nil, err
	}
	return c.success(c.respond(m("resource", r.kind, "uuid", r.uuid, "tasks", tasks, "command_included", sensitive), nil, nil), "resource_uuid", r.uuid)
}

func listTaskExecutions(c *call) (*response, error) {
	kind, _ := c.args.Get("resource").(string)
	if kind != "application" && kind != "service" {
		return c.fail("resource must be one of: application, service.")
	}
	if _, refused, err := c.uuidOf("uuid"); refused != nil || err != nil {
		return refused, err
	}
	taskUUID, refused, err := c.uuidOf("task_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	r, refused, err := c.resource(kind)
	if refused != nil || err != nil {
		return refused, err
	}
	task, err := c.one("SELECT id FROM scheduled_tasks WHERE team_id=$1 AND "+sqltext.Name(kind)+"_id=$2 AND uuid=$3", c.p.TeamID, r.id, taskUUID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return c.missing("Scheduled task", taskUUID)
	}
	sensitive := c.can("read:sensitive")
	total, err := c.count("SELECT 1 FROM scheduled_task_executions WHERE scheduled_task_id=$1", task.Get("id"))
	if err != nil {
		return nil, err
	}
	p := c.page()
	columns := sqltext.SQL("uuid,status,$2::boolean AS message_included,created_at,updated_at")
	if sensitive {
		columns += ",message"
	}
	rows, err := c.query("SELECT "+columns+" FROM scheduled_task_executions WHERE scheduled_task_id=$1 ORDER BY scheduled_task_executions.created_at DESC,id DESC"+limit(p), task.Get("id"), sensitive)
	if err != nil {
		return nil, err
	}
	redactMessages(rows)
	return c.success(c.respond(m("resource", kind, "uuid", r.uuid, "task_uuid", taskUUID, "message_included", sensitive, "executions", rows), nil,
		c.pagination(p, total, m("resource", kind, "uuid", r.uuid, "task_uuid", taskUUID))), "resource_uuid", taskUUID)
}

func listBackupExecutions(c *call) (*response, error) {
	if c.args.Get("storage_uuid") != nil || c.args.Get("resource") != nil {
		return volumeBackupExecutions(c)
	}
	databaseUUID, ok := c.text("database_uuid")
	if !ok {
		return c.fail("database_uuid argument is required. For a volume backup, pass resource, uuid, and storage_uuid instead.")
	}
	uuid, refused, err := c.uuidOf("scheduled_backup_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	database, err := c.find("database", databaseUUID)
	if err != nil {
		return nil, err
	}
	if database == nil {
		return c.fail("Database ["+databaseUUID+"] not found. For a volume backup of an application, database, or service, pass resource, uuid, and storage_uuid instead.", "resource_uuid", databaseUUID)
	}
	backup, err := c.one("SELECT id FROM scheduled_database_backups WHERE team_id=$1 AND uuid=$2 AND database_id=$3 AND database_type=$4", c.p.TeamID, uuid, database.id, morph(database.model))
	if err != nil {
		return nil, err
	}
	if backup == nil {
		return c.missing("Backup schedule", uuid)
	}
	sensitive := c.can("read:sensitive")
	total, err := c.count("SELECT 1 FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1", backup.Get("id"))
	if err != nil {
		return nil, err
	}
	p := c.page()
	columns := sqltext.SQL("uuid,status,$2::boolean AS message_included,size::bigint AS size,filename,created_at,updated_at")
	if sensitive {
		columns += ",message"
	}
	rows, err := c.query("SELECT "+columns+" FROM scheduled_database_backup_executions e WHERE scheduled_database_backup_id=$1 ORDER BY e.created_at DESC,id DESC"+limit(p), backup.Get("id"), sensitive)
	if err != nil {
		return nil, err
	}
	redactMessages(rows)
	return c.success(c.respond(m("database_uuid", databaseUUID, "scheduled_backup_uuid", uuid, "message_included", sensitive, "executions", rows), nil,
		c.pagination(p, total, m("database_uuid", databaseUUID, "scheduled_backup_uuid", uuid))), "resource_uuid", uuid)
}

func volumeBackupExecutions(c *call) (*response, error) {
	kind, _ := c.args.Get("resource").(string)
	if !slices.Contains([]string{"application", "database", "service"}, kind) {
		return c.fail("resource must be one of: application, database, service.")
	}
	p := c.page()
	uuid, storage := c.args.Get("uuid"), c.args.Get("storage_uuid")
	result, refused := c.callAPI(http.MethodGet, kind+"s/{uuid}/storages/{storage_uuid}/backups/executions", m("uuid", uuid, "storage_uuid", storage), m("page", p.number, "per_page", p.size))
	if refused != "" {
		return c.fail(refused)
	}
	context := []any{"resource", kind, "resource_uuid", apiwrite.String(uuid), "storage_uuid", apiwrite.String(storage)}
	if result.status >= 400 {
		return c.fail(result.message(), context...)
	}
	or := func(name string, fallback any) any {
		if value := result.body.Get(name); value != nil {
			return value
		}
		return fallback
	}
	return c.success(c.respond(m("resource", kind, "uuid", uuid, "storage_uuid", storage, "scheduled_backup_uuid", result.body.Get("uuid"),
		"message_included", or("message_included", false), "executions", or("executions", []any{})), nil,
		c.pagination(p, int(intOf(result.body.Get("total"))), m("resource", kind, "uuid", uuid, "storage_uuid", storage))), context...)
}

// redactMessages hides secrets in the free text of executions.
func redactMessages(rows []any) {
	for _, item := range rows {
		if message, ok := item.(fields).Get("message").(string); ok {
			item.(fields).Set("message", redaction.Secrets{}.Redact(message))
		}
	}
}

func listTemplates(c *call) (*response, error) {
	search, _ := c.args.Get("search").(string)
	search = phpvalue.ASCIILower(phpvalue.Trim(search))
	var catalog []composestore.Entry
	if err := c.write(func(u *apiwrite.Unit) (err error) {
		catalog, err = composestore.Catalog(u)
		return err
	}); err != nil {
		return nil, err
	}
	catalog = slices.Clone(catalog)
	slices.SortStableFunc(catalog, func(a, b composestore.Entry) int { return phpvalue.Compare(a.Key, b.Key) })
	templates := []any{}
	for _, entry := range catalog {
		word := func(key string) any {
			if value, ok := entry.Data.Get(key).(string); ok {
				return value
			}
			return nil
		}
		tags := []any{}
		if list, ok := entry.Data.Get("tags").([]any); ok {
			for _, tag := range list {
				if _, ok := tag.(string); ok {
					tags = append(tags, tag)
				}
			}
		}
		var port any
		switch value := entry.Data.Get("port").(type) {
		case nil, fields, []any:
		default:
			port = apiwrite.String(value)
		}
		if search != "" {
			words := []string{entry.Key, apiwrite.String(word("slogan")), apiwrite.String(word("category"))}
			names := make([]string, len(tags))
			for i := range tags {
				names[i] = tags[i].(string)
			}
			if !strings.Contains(phpvalue.ASCIILower(strings.Join(append(words, strings.Join(names, " ")), " ")), search) {
				continue
			}
		}
		templates = append(templates, m("type", entry.Key, "slogan", word("slogan"), "category", word("category"), "tags", tags, "documentation", word("documentation"), "port", port))
	}
	extra := m()
	if search != "" {
		extra.Set("search", search)
	}
	p := c.page()
	return c.success(c.respond(slicePage(p, templates), nil, c.pagination(p, len(templates), extra)))
}
