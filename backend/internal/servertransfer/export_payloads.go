package servertransfer

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/projecticon"
)

// maxIconBytes is MAX_PROJECT_ICON_BYTES.
const maxIconBytes = 2 << 20

func parseTimestamp(value any) (time.Time, error) {
	text := apiwrite.String(value)
	for _, layout := range []string{"2006-01-02 15:04:05.999999", isoTime, time.RFC3339Nano, time.DateOnly} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q", text)
}

func (e *exporter) privateKey(key *apiwrite.Record) *apiwrite.Map {
	out := e.fields(key, "uuid", "name", "description", "private_key")
	flags(out, key, "is_git_related")
	out.Set("fingerprint", key.Get("fingerprint"))
	return out
}

func (e *exporter) uuidOf(kind string, id any) any {
	if record := e.find(kind, id); record != nil {
		return record.UUID()
	}
	return nil
}

// notMoved are SKIP_SERVER_SETTINGS: they belong to the instance, or are the health of the server.
var notMoved = []string{"id", "server_id", "created_at", "updated_at", "is_reachable", "is_usable", "force_disabled", "sentinel_token", "sentinel_custom_url",
	"is_sentinel_enabled", "is_sentinel_debug_enabled", "cloudflare_tunnel_integration_token_id", "patch_check_result", "patch_check_error", "patch_checked_at",
	"auto_security_updates_last_run", "image_candidate_scans_today", "image_candidate_scans_date", "ssh_host_key_pending"}

func (e *exporter) serverPayload() *apiwrite.Map {
	settings := apiwrite.M()
	for _, field := range e.settings.Fields() {
		if !slices.Contains(notMoved, field) {
			settings.Set(field, e.attribute(e.settings, field))
		}
	}
	settings.Set("cloudflare_tunnel_integration_token_uuid", e.uuidOf("integration_token", e.settings.Raw("cloudflare_tunnel_integration_token_id")))

	port := apiwrite.ServerPort(e.server)
	if port == 0 {
		port = 22
	}
	proxy, _ := apiwrite.Decode([]byte(text1(e.server.Raw("proxy"))))
	if proxy == nil {
		proxy = apiwrite.M()
	}
	role := apiwrite.ServerRole(e.settings)
	out := e.fields(e.server, "uuid", "name", "description")
	for _, pair := range [][2]any{{"ip", apiwrite.ServerIP(e.server)}, {"port", port}, {"user", text1(e.attribute(e.server, "user"))}, {"proxy", proxy},
		{"server_role", role}, {"is_build_server", role == "build"}, {"cloud_provider_token_uuid", e.uuidOf("cloud_provider_token", e.server.Raw("cloud_provider_token_id"))}} {
		out.Set(pair[0].(string), pair[1])
	}
	for _, field := range []string{"hetzner_server_id", "vultr_instance_id", "digitalocean_droplet_id", "hostinger_virtual_machine_id", "proxy_error_page", "swarm_cluster"} {
		out.Set(field, e.attribute(e.server, field))
	}
	out.Set("settings", settings)
	return out
}

func (e *exporter) destinationPayloads() []any {
	list := []any{}
	for _, kind := range [][2]string{{"standalone_docker", "standalone"}, {"swarm_docker", "swarm"}} {
		for _, destination := range e.list(kind[0], "id", "server_id=$1", e.server.ID()) {
			out := e.fields(destination, "uuid", "name", "network")
			out.Set("type", kind[1])
			list = append(list, out)
		}
	}
	return list
}

func (e *exporter) project(project *apiwrite.Record) *apiwrite.Map {
	out := e.fields(project, "uuid", "name", "description")
	out.Set("icon", e.icon(project))
	out.Set("shared_environment_variables", e.sharedVariables("type='project' AND project_id=$1", project.ID()))
	environments := []any{}
	// The other environments have no resource on this server, so they stay.
	for _, environment := range e.list("environment", "name", "project_id=$1 AND id=ANY($2)", project.ID(), e.environmentIDs()) {
		environments = append(environments, e.environment(environment))
	}
	out.Set("environments", environments)
	return out
}

func (e *exporter) environment(environment *apiwrite.Record) *apiwrite.Map {
	in := func(records []*apiwrite.Record) []*apiwrite.Record {
		return slices.DeleteFunc(slices.Clone(records), func(r *apiwrite.Record) bool { return apiwrite.Int(r.Raw("environment_id")) != environment.ID() })
	}
	applications, databases, services := in(e.applications), in(e.databases), in(e.services)
	uuids := []string{}
	for _, resource := range slices.Concat(applications, databases, services) {
		uuids = append(uuids, resource.UUID())
	}
	positions := apiwrite.M()
	if stored, ok := environment.Get("canvas_positions").(*apiwrite.Map); ok {
		for _, uuid := range stored.Keys() {
			if slices.Contains(uuids, uuid) {
				positions.Set(uuid, stored.Get(uuid))
			}
		}
	}
	out := e.fields(environment, "uuid", "name", "description")
	out.Set("canvas_positions", positions)
	out.Set("shared_environment_variables", e.sharedVariables("type='environment' AND environment_id=$1", environment.ID()))
	out.Set("applications", each(applications, e.application))
	out.Set("databases", each(databases, e.database))
	out.Set("services", each(services, e.service))
	out.Set("resource_links", e.links(environment, map[string][]*apiwrite.Record{"application": applications, "database": databases, "service": services}))
	return out
}

func (e *exporter) icon(project *apiwrite.Record) any {
	if !filled(project.Get("icon_path")) {
		return nil
	}
	name := project.Text("name")
	contents, err := projecticon.Contents(e.Unit, project)
	if err != nil || len(contents) == 0 {
		e.warnings = append(e.warnings, "The icon of project "+name+" cannot be read, so it is not transferred. Upload it again on the target instance.")
		return nil
	}
	if len(contents) > maxIconBytes {
		e.warnings = append(e.warnings, "The icon of project "+name+" is larger than 2 MB, so it is not transferred. Upload it again on the target instance.")
		return nil
	}
	extension := strings.ToLower(strings.TrimPrefix(path.Ext(project.Text("icon_path")), "."))
	if extension == "" {
		extension = "jpg"
	}
	mime, _, _ := strings.Cut(http.DetectContentType(contents), ";")
	return apiwrite.M("content_base64", base64.StdEncoding.EncodeToString(contents), "extension", extension, "mime", mime)
}

// links are the canvas links whose two resources both move.
func (e *exporter) links(environment *apiwrite.Record, resources map[string][]*apiwrite.Record) []any {
	ends := map[string]*apiwrite.Map{}
	for kind, records := range resources {
		for _, r := range records {
			ends[r.Model.Class+"|"+fmt.Sprint(r.ID())] = apiwrite.M("kind", kind, "uuid", r.UUID())
		}
	}
	list := []any{}
	for _, link := range e.list("resource_link", "id", "environment_id=$1", environment.ID()) {
		source, target := ends[morphKey(link, "source")], ends[morphKey(link, "target")]
		if source == nil || target == nil {
			e.leftOutLinks++
			continue
		}
		list = append(list, apiwrite.M("uuid", link.UUID(), "label", link.Get("label"), "source", source, "target", target))
	}
	return list
}

func morphKey(record *apiwrite.Record, relation string) string {
	return record.Text(relation+"_type") + "|" + text1(record.Raw(relation+"_id"))
}

func (e *exporter) runnerConfig() *apiwrite.Map {
	c := e.runner
	labels := e.attribute(c, "labels")
	if labels == nil {
		labels = []any{}
	}
	out := apiwrite.M("uuid", c.UUID(), "github_app_uuid", e.uuidOf("github_app", c.Raw("github_app_id")), "labels", labels)
	flags(out, c, "is_enabled", "is_dedicated", "allow_pull_requests")
	for _, field := range []string{"max_runners", "docker_mode", "runner_image", "cpu_limit", "memory_limit", "capacity_wait_timeout", "idle_timeout", "job_timeout"} {
		out.Set(field, e.attribute(c, field))
	}
	return out
}

// destinationOf is the uuid of the destination, when it is on this server.
func (e *exporter) destinationOf(resource *apiwrite.Record) any {
	if uuid, ok := e.destinations[morphKey(resource, "destination")]; ok {
		return uuid
	}
	return nil
}

func (e *exporter) application(app *apiwrite.Record) *apiwrite.Map {
	settings := apiwrite.M()
	if row := first(e.list("application_setting", "id", "application_id=$1", app.ID())); row != nil {
		for _, field := range decisionOf("application_setting").Fillable {
			if field != "application_id" && field != "id" {
				settings.Set(field, e.attribute(row, field))
			}
		}
	}
	var source any
	if origin := e.source(app); origin != nil {
		source = apiwrite.M("type", origin.Model.Type, "uuid", origin.UUID(), "system_wide", apiwrite.Bool(origin.Get("is_system_wide")))
	}
	previews := []any{}
	for _, preview := range e.previews(app) {
		previews = append(previews, e.preview(preview))
	}
	return apiwrite.M(
		"type", "application",
		"uuid", app.UUID(),
		"destination_uuid", e.destinationOf(app),
		"attributes", e.fields(app, attributes("application")...),
		"settings", settings,
		"environment_variables", e.variables(app, " AND NOT is_preview"),
		"environment_variables_preview", e.variables(app, " AND is_preview"),
		"persistent_storages", e.persistentStorages(app),
		"file_storages", e.fileStorages(app),
		"scheduled_tasks", e.tasks(app),
		"tags", e.tags(app),
		"previews", previews,
		"databases", each(e.parts("service_database", app), e.serviceDatabase),
		"secret_manager_links", e.secretLinks(app),
		"source", source,
		"private_key_uuid", e.uuidOf("private_key", app.Raw("private_key_id")),
		"had_git_source", filled(app.Raw("source_id")),
		"had_private_key", filled(app.Raw("private_key_id")),
		"checks_health_check_response_text", true,
	)
}

func (e *exporter) preview(preview *apiwrite.Record) *apiwrite.Map {
	out := e.fields(preview, "uuid", "pull_request_id", "pull_request_html_url", "pull_request_issue_comment_id", "fqdn", "status", "git_type",
		"docker_compose_domains", "docker_registry_image_tag", "domain_port_overrides", "max_restart_count", "is_fork_pull_request", "pending_approval_commit", "approved_commit")
	out.Set("approved_at", isoOf(preview.Raw("approved_at")))
	out.Set("keeps_production_values", preview.Get("keeps_production_values"))
	out.Set("is_same_repository", preview.Get("is_same_repository"))
	out.Set("persistent_storages", e.persistentStorages(preview))
	return out
}

func (e *exporter) database(database *apiwrite.Record) *apiwrite.Map {
	fields := e.fields(database, attributes(database.Model.Type)...)
	if !fields.Has("config_key") {
		fields.Set("config_key", nil) // PHP also writes it for a table without the column.
	}
	return apiwrite.M(
		"type", strings.TrimPrefix(database.Model.Class, `App\Models\`),
		"model", database.Model.Class,
		"uuid", database.UUID(),
		"destination_uuid", e.destinationOf(database),
		"attributes", fields,
		"environment_variables", e.variables(database, ""),
		"persistent_storages", e.persistentStorages(database),
		"file_storages", e.fileStorages(database),
		"tags", e.tags(database),
		"scheduled_backups", each(e.databaseBackups(database), e.databaseBackup),
		"secret_manager_links", e.secretLinks(database),
	)
}

func (e *exporter) service(service *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M(
		"type", "service",
		"uuid", service.UUID(),
		"destination_uuid", e.destinationOf(service),
		"attributes", e.fields(service, attributes("service")...),
		"environment_variables", e.variables(service, ""),
		"scheduled_tasks", e.tasks(service),
		"tags", e.tags(service),
		"secret_manager_links", e.secretLinks(service),
		"applications", each(e.parts("service_application", service), e.serviceApplication),
		"databases", each(e.parts("service_database", service), e.serviceDatabase),
	)
}

// flat are the fields of a part that older bundles have outside the attributes.
func (e *exporter) flat(out *apiwrite.Map, part *apiwrite.Record, plain, off, on []string) {
	for _, field := range plain {
		if part.Has(field) {
			out.Set(field, e.attribute(part, field))
		} else {
			out.Set(field, nil) // Only some parts have the column.
		}
	}
	flags(out, part, off...)
	for _, field := range on {
		out.Set(field, part.Get(field) == nil || apiwrite.Bool(part.Get(field)))
	}
}

func (e *exporter) serviceApplication(app *apiwrite.Record) *apiwrite.Map {
	fields := e.fields(app, attributes("service_application")...)
	out := apiwrite.M("uuid", app.UUID(), "attributes", fields)
	e.flat(out, app, []string{"name", "fqdn", "image", "ports", "exposes", "human_name", "description", "traefik_certificate_resolver"},
		[]string{"exclude_from_status", "required_fqdn", "is_log_drain_enabled", "is_include_timestamps"}, []string{"is_gzip_enabled", "is_stripprefix_enabled"})
	out.Set("environment_variables", e.variables(app, ""))
	out.Set("persistent_storages", e.persistentStorages(app))
	out.Set("file_storages", e.fileStorages(app))
	return out
}

func (e *exporter) serviceDatabase(database *apiwrite.Record) *apiwrite.Map {
	fields := e.fields(database, attributes("service_database")...)
	// A removed database keeps its row for its backups, and the target must not offer it as a backup target.
	fields.Set("is_removed_from_compose", apiwrite.Bool(database.Get("is_removed_from_compose")))
	out := apiwrite.M("uuid", database.UUID(), "attributes", fields)
	e.flat(out, database, []string{"name", "human_name", "description", "image", "ports", "exposes", "public_port", "public_port_timeout", "custom_type"},
		[]string{"exclude_from_status", "is_log_drain_enabled", "is_include_timestamps", "is_public"}, []string{"is_gzip_enabled", "is_stripprefix_enabled"})
	out.Set("persistent_storages", e.persistentStorages(database))
	out.Set("file_storages", e.fileStorages(database))
	out.Set("scheduled_backups", each(e.databaseBackups(database), e.databaseBackup))
	return out
}

func (e *exporter) sharedVariables(where string, args ...any) []any {
	list := []any{}
	for _, variable := range e.list("shared_environment_variable", "id", where, args...) {
		// The target creates these two itself.
		if slices.Contains([]string{"COOLIFY_SERVER_UUID", "COOLIFY_SERVER_NAME"}, variable.Text("key")) {
			continue
		}
		out := e.fields(variable, "key", "value")
		flags(out, variable, "is_multiline", "is_literal", "is_shown_once")
		out.Set("comment", variable.Get("comment"))
		list = append(list, out)
	}
	return list
}

func (e *exporter) variables(resource *apiwrite.Record, and string) []any {
	list := []any{}
	for _, variable := range e.list("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2"+and, resource.Model.Class, resource.ID()) {
		out := apiwrite.M("uuid", variable.UUID(), "key", variable.Get("key"), "value", nil)
		value, err := envvars.Value(e.Unit, variable)
		if err != nil {
			panic(stop{Problem("Cannot decrypt the variable " + variable.Text("key") + ". This instance APP_KEY does not match the key that encrypted the data. Restore the original APP_KEY or save the value again.")})
		}
		if value != nil {
			out.Set("value", *value)
		}
		flags(out, variable, "is_literal", "is_multiline", "is_preview", "is_production_value_copy", "is_runtime", "is_buildtime", "is_shown_once")
		out.Set("is_shared", must(envvars.IsShared(e.Unit, variable)))
		flags(out, variable, "is_required", "uses_legacy_escaping", "preserve_compose_null")
		for _, field := range []string{"comment", "compose_services", "order", "config_meta", "version"} {
			out.Set(field, variable.Get(field))
		}
		list = append(list, out)
	}
	return list
}

func (e *exporter) persistentStorages(resource *apiwrite.Record) []any {
	return each(e.morph("local_persistent_volume", "resource", "id", resource), func(volume *apiwrite.Record) *apiwrite.Map {
		out := e.fields(volume, "uuid", "name", "mount_path", "host_path")
		flags(out, volume, "is_preview_suffix_enabled", "is_external", "ignores_compose_driver_options")
		out.Set("standalone_sqlite_uuid", e.uuidOf("standalone_sqlite", volume.Raw("standalone_sqlite_id")))
		return out
	})
}

func (e *exporter) fileStorages(resource *apiwrite.Record) []any {
	return each(e.morph("local_file_volume", "resource", "id", resource), func(file *apiwrite.Record) *apiwrite.Map {
		out := e.fields(file, "uuid", "fs_path", "mount_path", "content")
		flags(out, file, "is_directory", "is_host_file")
		out.Set("chown", file.Get("chown"))
		out.Set("chmod", file.Get("chmod"))
		flags(out, file, "is_based_on_git", "is_preview_suffix_enabled", "pending_initialization")
		out.Set("compose_status", file.Get("compose_status"))
		return out
	})
}

func (e *exporter) tasks(resource *apiwrite.Record) []any {
	return each(e.list("scheduled_task", "name", resource.Model.Type+"_id=$1", resource.ID()), func(task *apiwrite.Record) *apiwrite.Map {
		out := e.fields(task, "uuid", "name", "command", "frequency", "container", "timeout")
		for _, field := range []string{"use_shell", "enabled"} {
			out.Set(field, task.Get(field) == nil || apiwrite.Bool(task.Get(field)))
		}
		out.Set("disabled_reason", task.Get("disabled_reason"))
		return out
	})
}

func (e *exporter) tags(resource *apiwrite.Record) []any {
	return each(e.list("tag", "id", "id IN (SELECT tag_id FROM taggables WHERE taggable_type=$1 AND taggable_id=$2)", resource.Model.Class, resource.ID()),
		func(tag *apiwrite.Record) *apiwrite.Map { return e.fields(tag, "uuid", "name") })
}

// destinationsOf sets the storages of a backup schedule: the main one, and all selected ones with the main one first.
func (e *exporter) destinationsOf(out *apiwrite.Map, kind string, schedule *apiwrite.Record) {
	primary := schedule.Raw("s3_storage_id")
	main := e.uuidOf("s3_storage", primary)
	uuids := []any{}
	selected := e.list("s3_storage", "(id IS NOT DISTINCT FROM $2) DESC, name", "id=ANY($1)", e.selectedIDs(kind, schedule), primary)
	for _, storage := range selected {
		uuids = append(uuids, storage.UUID())
	}
	if len(uuids) == 0 && main != nil {
		uuids = append(uuids, main)
	}
	out.Set("s3_storage_uuid", main)
	out.Set("s3_storage_uuids", uuids)
	out.Set("had_s3_storage", filled(primary))
}

func (e *exporter) databaseBackup(backup *apiwrite.Record) *apiwrite.Map {
	out := e.fields(backup, "uuid", "description")
	flags(out, backup, "enabled", "save_s3")
	out.Set("frequency", backup.Get("frequency"))
	out.Set("databases_to_backup", backup.Get("databases_to_backup"))
	flags(out, backup, "dump_all")
	for _, field := range []string{"database_backup_retention_amount_locally", "database_backup_retention_days_locally", "database_backup_retention_max_storage_locally",
		"database_backup_retention_amount_s3", "database_backup_retention_days_s3", "database_backup_retention_max_storage_s3", "timeout"} {
		out.Set(field, backup.Get(field))
	}
	flags(out, backup, "disable_local_backup")
	out.Set("missing_backup_notification_days", backup.Get("missing_backup_notification_days"))
	e.destinationsOf(out, "database", backup)
	return out
}

func (e *exporter) volumeBackups() []any {
	list := []any{}
	for _, volume := range e.volumes() {
		kind := "persistent_volume"
		if volume.Model.Type == "local_file_volume" {
			kind = "file_volume"
		}
		for _, backup := range e.volumeSchedules(volume) {
			out := apiwrite.M("uuid", backup.UUID(), "backupable_kind", kind, "backupable_uuid", volume.UUID(), "frequency", backup.Get("frequency"))
			flags(out, backup, "enabled", "save_s3", "disable_local_backup", "stop_during_backup")
			for _, field := range []string{"retention_amount_locally", "retention_days_locally", "retention_max_storage_locally",
				"retention_amount_s3", "retention_days_s3", "retention_max_storage_s3", "timeout", "missing_backup_notification_days"} {
				out.Set(field, backup.Get(field))
			}
			e.destinationsOf(out, "volume", backup)
			list = append(list, out)
		}
	}
	return list
}

func (e *exporter) githubApp(app *apiwrite.Record) *apiwrite.Map {
	out := e.fields(app, "uuid", "name", "organization", "api_url", "html_url", "custom_user", "custom_port", "app_id", "installation_id", "installation_account",
		"client_id", "client_secret", "webhook_secret")
	out.Set("is_system_wide", false)
	flags(out, app, "is_public")
	for _, field := range []string{"contents", "metadata", "pull_requests", "deployments", "administration", "organization_self_hosted_runners", "actions", "webhook_events", "runner_group_id"} {
		out.Set(field, e.attribute(app, field))
	}
	out.Set("private_key_uuid", e.uuidOf("private_key", app.Raw("private_key_id")))
	out.Set("webhook_url_hint", "/webhooks/source/github/events")
	return out
}

func (e *exporter) gitlabApp(app *apiwrite.Record) *apiwrite.Map {
	out := e.fields(app, "uuid", "name", "organization", "api_url", "html_url", "custom_port", "custom_user")
	out.Set("is_system_wide", false)
	flags(out, app, "is_public")
	for _, field := range []string{"app_id", "app_secret", "oauth_id", "client_id", "client_secret", "access_token", "refresh_token", "expires_at", "redirect_uri",
		"group_name", "public_key", "webhook_token", "deploy_key_id"} {
		out.Set(field, e.attribute(app, field))
	}
	out.Set("private_key_uuid", e.uuidOf("private_key", app.Raw("private_key_id")))
	out.Set("webhook_url_hint", "/webhooks/source/gitlab/events")
	return out
}

func (e *exporter) giteaApp(app *apiwrite.Record) *apiwrite.Map {
	out := e.fields(app, "uuid", "name", "organization", "api_url", "html_url", "custom_port", "custom_user")
	out.Set("is_system_wide", false)
	flags(out, app, "is_public")
	for _, field := range []string{"client_id", "client_secret", "access_token", "refresh_token", "expires_at", "redirect_uri", "webhook_secret"} {
		out.Set(field, e.attribute(app, field))
	}
	out.Set("private_key_uuid", e.uuidOf("private_key", app.Raw("private_key_id")))
	out.Set("webhook_url_hint", "/webhooks/source/gitea/events")
	return out
}

func (e *exporter) storage(storage *apiwrite.Record) *apiwrite.Map {
	out := e.fields(storage, "uuid", "type", "name", "description", "region", "key", "secret", "bucket", "endpoint")
	pathStyle := storage.Get("use_path_style_endpoint")
	out.Set("use_path_style_endpoint", pathStyle == nil || apiwrite.Bool(pathStyle))
	out.Set("private_key_uuid", e.uuidOf("private_key", storage.Raw("private_key_id")))
	out.Set("sftp_host_key", storage.Get("sftp_host_key"))
	flags(out, storage, "skip_tls_verification", "is_usable")
	return out
}

func (e *exporter) dnsZone(zone *apiwrite.Record) *apiwrite.Map {
	out := apiwrite.M("uuid", zone.UUID(), "integration_token_uuid", e.uuidOf("integration_token", zone.Raw("integration_token_id")))
	for _, field := range []string{"provider_zone_id", "name", "account_id", "account_name"} {
		out.Set(field, e.attribute(zone, field))
	}
	return out
}

// dnsRecords are the managed records that only resources of the server use. This instance keeps a record that another resource also uses.
type dnsRecords struct {
	*exporter
	records    []*apiwrite.Record
	resources  map[string]*apiwrite.Map // Class|id => kind and uuid. Nil for a deleted preview.
	references map[int64][]*apiwrite.Record
	zoneByID   map[int64]*apiwrite.Record
}

func (e *exporter) dnsRecords() *dnsRecords {
	d := &dnsRecords{exporter: e, resources: map[string]*apiwrite.Map{}, references: map[int64][]*apiwrite.Record{}, zoneByID: map[int64]*apiwrite.Record{}}
	add := func(record *apiwrite.Record, kind string) {
		d.resources[record.Model.Class+"|"+fmt.Sprint(record.ID())] = apiwrite.M("kind", kind, "uuid", record.UUID())
	}
	add(e.server, "server") // It owns the record of its Cloudflare tunnel.
	for _, application := range e.applications {
		add(application, "application")
		for _, preview := range must(e.ListTrashed("application_preview", "id", "application_id=$1", application.ID())) {
			add(preview, "preview")
			if preview.Raw("deleted_at") != nil {
				d.resources[preview.Model.Class+"|"+fmt.Sprint(preview.ID())] = nil
			}
		}
	}
	for _, service := range e.services {
		for _, part := range e.parts("service_application", service) {
			add(part, "service_application")
		}
	}
	keys := []string{}
	for key := range d.resources {
		keys = append(keys, key)
	}
	for _, record := range e.list("managed_dns_record", "name", "id IN (SELECT managed_dns_record_id FROM managed_dns_record_references WHERE resource_type||'|'||resource_id=ANY($1))", keys) {
		zone := e.find("dns_provider_zone", record.Raw("dns_provider_zone_id"))
		ofTeam := func(token any) bool {
			owner := e.find("integration_token", token)
			return owner != nil && apiwrite.Int(owner.Raw("team_id")) == e.team
		}
		if apiwrite.Int(record.Raw("team_id")) != e.team || !ofTeam(record.Raw("integration_token_id")) || zone == nil || !ofTeam(zone.Raw("integration_token_id")) {
			e.warnings = append(e.warnings, "DNS record "+record.Text("name")+" is not transferred, because its DNS provider token belongs to another team. The target instance does not manage it.")
			continue
		}
		references := e.list("managed_dns_record_reference", "id", "managed_dns_record_id=$1", record.ID())
		shared, live := false, false
		for _, reference := range references {
			resource, moves := d.resources[morphKey(reference, "resource")]
			shared, live = shared || !moves, live || resource != nil
		}
		switch {
		case shared:
			e.warnings = append(e.warnings, "DNS record "+record.Text("name")+" stays managed by this instance, because a resource that is not transferred also uses it. The target instance does not update or delete it.")
		case live:
			d.records = append(d.records, record)
			d.references[record.ID()] = references
			d.zoneByID[record.ID()] = zone
		}
	}
	return d
}

func (d *dnsRecords) zones() []*apiwrite.Record {
	list := []*apiwrite.Record{}
	for _, record := range d.records {
		list = append(list, d.zoneByID[record.ID()])
	}
	return unique(list)
}

func (d *dnsRecords) record(record *apiwrite.Record) *apiwrite.Map {
	out := apiwrite.M("uuid", record.UUID(), "integration_token_uuid", d.uuidOf("integration_token", record.Raw("integration_token_id")),
		"dns_provider_zone_uuid", d.zoneByID[record.ID()].UUID())
	for _, field := range []string{"provider_record_id", "type", "name", "content"} {
		out.Set(field, d.attribute(record, field))
	}
	flags(out, record, "owned")
	references := []any{}
	for _, reference := range d.references[record.ID()] {
		if resource := d.resources[morphKey(reference, "resource")]; resource != nil {
			references = append(references, resource)
		}
	}
	out.Set("ownership_comment", dns.OwnershipComment(record))
	out.Set("references", references)
	return out
}

func (e *exporter) integrationTokens(d *dnsRecords) []*apiwrite.Record {
	list := []any{e.settings.Raw("cloudflare_tunnel_integration_token_id")}
	for _, resource := range e.resources() {
		for _, link := range e.morph("secret_manager_link", "resourceable", "id", resource) {
			list = append(list, link.Raw("integration_token_id"))
		}
	}
	for _, record := range d.records {
		list = append(list, record.Raw("integration_token_id"), d.zoneByID[record.ID()].Raw("integration_token_id"))
	}
	tokens := []*apiwrite.Record{}
	for _, id := range list {
		if apiwrite.Bool(id) {
			tokens = append(tokens, e.owned("integration_token", "integration token", id))
		}
	}
	return unique(tokens)
}

func (e *exporter) secretLinks(resource *apiwrite.Record) []any {
	return each(e.morph("secret_manager_link", "resourceable", "name", resource), func(link *apiwrite.Record) *apiwrite.Map {
		name := link.Get("name")
		if name == nil {
			name = "default"
		}
		return apiwrite.M("uuid", link.UUID(), "name", name, "integration_token_uuid", e.uuidOf("integration_token", link.Raw("integration_token_id")), "settings", e.attribute(link, "settings"))
	})
}

func (e *exporter) certificates() []any {
	kinds := map[string]string{}
	for _, kind := range slices.Concat([]string{"application", "service", "service_application", "service_database", "application_preview"}, apiwrite.Databases) {
		kinds[apiwrite.ModelOf(kind).Class] = kind
	}
	return each(e.list("ssl_certificate", "id", "server_id=$1", e.server.ID()), func(certificate *apiwrite.Record) *apiwrite.Map {
		var kind, uuid any
		if model, ok := kinds[certificate.Text("resource_type")]; ok && apiwrite.Bool(certificate.Raw("resource_id")) {
			if resource := e.find(model, certificate.Raw("resource_id")); resource != nil {
				uuid, kind = resource.UUID(), model
				if model != "application" && model != "service" {
					kind = strings.TrimPrefix(resource.Model.Class, `App\Models\`)
				}
			}
		}
		out := e.fields(certificate, "ssl_certificate", "ssl_private_key", "configuration_dir", "mount_path", "common_name", "subject_alternative_names")
		out.Set("valid_until", isoOf(certificate.Raw("valid_until")))
		flags(out, certificate, "is_ca_certificate")
		out.Set("resource_kind", kind)
		out.Set("resource_uuid", uuid)
		return out
	})
}

var policyFields = []string{"gate_mode", "on_scan_error", "count_medium"}

// scanPolicies are the scan rules of the server and its applications. A rule
// that the server inherits from its team moves as a rule of the server, so the
// gate is not weaker on the target.
func (e *exporter) scanPolicies() []any {
	inherited := apiwrite.M()
	team := first(e.list("image_scan_policy", "id", "scope_type=$1 AND scope_id=$2", apiwrite.ModelOf("team").Class, e.team))
	for _, field := range policyFields {
		if team != nil && team.Get(field) != nil {
			inherited.Set(field, team.Get(field))
		}
	}
	uuids := map[int64]string{}
	for _, application := range e.applications {
		uuids[application.ID()] = application.UUID()
	}
	list, ofServer := []any{}, false
	for _, policy := range e.list("image_scan_policy", "id", "scope_type=$1 AND scope_id=$2 OR scope_type=$3 AND scope_id=ANY($4)",
		e.server.Model.Class, e.server.ID(), apiwrite.ModelOf("application").Class, ids(e.applications)) {
		isServer := policy.Text("scope_type") == e.server.Model.Class
		out := apiwrite.M("scope_kind", "application", "scope_uuid", uuids[apiwrite.Int(policy.Raw("scope_id"))])
		if isServer {
			ofServer = true
			out = apiwrite.M("scope_kind", "server", "scope_uuid", e.server.UUID())
		}
		for _, field := range policyFields {
			value := policy.Get(field)
			if value == nil && isServer {
				value = inherited.Get(field)
			}
			out.Set(field, value)
		}
		list = append(list, out)
	}
	if !ofServer && inherited.Len() > 0 {
		out := apiwrite.M("scope_kind", "server", "scope_uuid", e.server.UUID())
		for _, field := range policyFields {
			out.Set(field, inherited.Get(field))
		}
		list = append([]any{out}, list...)
	}
	return list
}

// scanIgnores are the ignores of the resources. Ignores of the whole team stay.
func (e *exporter) scanIgnores() []any {
	resources := map[string][2]string{}
	add := func(records []*apiwrite.Record, kind string) {
		for _, r := range records {
			resources[r.Model.Class+"|"+fmt.Sprint(r.ID())] = [2]string{kind, r.UUID()}
		}
	}
	add(e.applications, "application")
	add(e.databases, "database")
	for _, service := range e.services {
		add(e.parts("service_application", service), "service_application")
		add(e.parts("service_database", service), "service_database")
	}
	list := []any{}
	for _, ignore := range e.list("image_scan_ignore", "id", "team_id=$1 AND resource_type IS NOT NULL", e.team) {
		resource, ok := resources[morphKey(ignore, "resource")]
		if !ok {
			continue
		}
		out := apiwrite.M("resource_kind", resource[0], "resource_uuid", resource[1])
		for _, field := range []string{"vulnerability_id", "package", "reason"} {
			out.Set(field, ignore.Get(field))
		}
		out.Set("expires_at", isoOf(ignore.Raw("expires_at")))
		list = append(list, out)
	}
	return list
}
