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
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/pictures"
	"app/internal/sqltext"
	"app/models"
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

func (e *exporter) privateKey(key *models.PrivateKey) *apiwrite.Map {
	return apiwrite.M("uuid", key.UUID, "name", key.Name, "description", key.Description, "private_key", e.open(&key.PrivateKey, "private_key", "private key "+key.UUID),
		"is_git_related", key.IsGitRelated, "fingerprint", key.Fingerprint)
}

// uuidOf is the uuid of a row, or nil. The ID can be NULL.
func uuidOf[T models.Model](e *exporter, id any) any {
	if phpvalue.Plain(id) == nil {
		return nil
	}
	for _, uuid := range must(models.Pluck[T, string](e.Ctx, "uuid", "id", "id=$1", id)) {
		return uuid
	}
	return nil
}

// notMoved are SKIP_SERVER_SETTINGS: they belong to the instance, or are the health of the server.
var notMoved = []string{"id", "server_id", "created_at", "updated_at", "is_reachable", "is_usable", "force_disabled", "sentinel_token", "sentinel_custom_url",
	"is_sentinel_enabled", "is_sentinel_debug_enabled", "cloudflare_tunnel_integration_token_id", "patch_check_result", "patch_check_error", "patch_checked_at",
	"auto_security_updates_last_run", "image_candidate_scans_today", "image_candidate_scans_date", "ssh_host_key_pending"}

func (e *exporter) serverPayload() *apiwrite.Map {
	settings, columns := apiwrite.M(), must(models.Record(e.Ctx, e.settings))
	for _, field := range columns.Fields() {
		if !slices.Contains(notMoved, field) {
			settings.Set(field, e.attribute(columns, field))
		}
	}
	settings.Set("cloudflare_tunnel_integration_token_uuid", uuidOf[models.IntegrationToken](e, e.settings.CloudflareTunnelIntegrationTokenID))

	server := must(models.Record(e.Ctx, e.server)) // The accessors clean the login of older rows.
	port := apiwrite.ServerPort(server)
	if port == 0 {
		port = 22
	}
	proxy, _ := apiwrite.Decode([]byte(apiwrite.String(server.Raw("proxy"))))
	if proxy == nil {
		proxy = apiwrite.M()
	}
	role := e.settings.EffectiveRole()
	return apiwrite.M(
		"uuid", e.server.UUID, "name", e.server.Name, "description", e.server.Description,
		"ip", apiwrite.ServerIP(server), "port", port, "user", apiwrite.ServerUser(server), "proxy", proxy,
		"detected_traefik_version", e.server.DetectedTraefikVersion,
		"server_role", role, "is_build_server", role == "build",
		"cloud_provider_token_uuid", uuidOf[models.CloudProviderToken](e, e.server.CloudProviderTokenID),
		"hetzner_server_id", e.server.HetznerServerID, "vultr_instance_id", e.server.VultrInstanceID, "digitalocean_droplet_id", e.server.DigitalOceanDropletID,
		"hostinger_virtual_machine_id", e.server.HostingerVirtualMachineID, "proxy_error_page", e.server.ProxyErrorPage, "swarm_cluster", e.server.SwarmCluster,
		"settings", settings,
	)
}

func (e *exporter) destinationPayloads() []any {
	list := []any{}
	for _, kind := range [][2]string{{"standalone_docker", "standalone"}, {"swarm_docker", "swarm"}} {
		for _, destination := range e.list(kind[0], "id", "server_id=$1", e.server.ID) {
			out := e.fields(destination, "uuid", "name", "network")
			out.Set("type", kind[1])
			list = append(list, out)
		}
	}
	return list
}

func (e *exporter) project(project *models.Project) *apiwrite.Map {
	out := apiwrite.M("uuid", project.UUID, "name", project.Name, "description", project.Description, "icon", e.icon(project),
		"shared_environment_variables", e.sharedVariables("type='project' AND project_id=$1", project.ID))
	environments := []any{}
	// The other environments have no resource on this server, so they stay.
	for _, environment := range must(models.List[models.Environment](e.Ctx, "name", "project_id=$1 AND id=ANY($2)", project.ID, e.environmentIDs())) {
		environments = append(environments, e.environment(environment))
	}
	out.Set("environments", environments)
	return out
}

func (e *exporter) environment(environment *models.Environment) *apiwrite.Map {
	in := func(records []*apiwrite.Record) []*apiwrite.Record {
		return slices.DeleteFunc(slices.Clone(records), func(r *apiwrite.Record) bool { return apiwrite.Int(r.Raw("environment_id")) != environment.ID })
	}
	applications, databases, services := in(e.applications), in(e.databases), in(e.services)
	uuids := []string{}
	for _, resource := range slices.Concat(applications, databases, services) {
		uuids = append(uuids, resource.UUID())
	}
	positions := apiwrite.M()
	if stored, ok := environment.CanvasPositions.Decode().(*apiwrite.Map); ok {
		for _, uuid := range stored.Keys() {
			if slices.Contains(uuids, uuid) {
				positions.Set(uuid, stored.Get(uuid))
			}
		}
	}
	return apiwrite.M(
		"uuid", environment.UUID, "name", environment.Name, "description", environment.Description,
		"canvas_positions", positions,
		"shared_environment_variables", e.sharedVariables("type='environment' AND environment_id=$1", environment.ID),
		"applications", each(applications, e.application),
		"databases", each(databases, e.database),
		"services", each(services, e.service),
		"resource_links", e.links(environment, map[string][]*apiwrite.Record{"application": applications, "database": databases, "service": services}),
	)
}

func (e *exporter) icon(project *models.Project) any {
	if !apiwrite.Filled(project.IconPath) {
		return nil
	}
	contents, err := pictures.ProjectIcon(e.Unit, project)
	if err != nil || len(contents) == 0 {
		e.warnings = append(e.warnings, "The icon of project "+project.Name+" cannot be read, so it is not transferred. Upload it again on the target instance.")
		return nil
	}
	if len(contents) > maxIconBytes {
		e.warnings = append(e.warnings, "The icon of project "+project.Name+" is larger than 2 MB, so it is not transferred. Upload it again on the target instance.")
		return nil
	}
	extension := strings.ToLower(strings.TrimPrefix(path.Ext(*project.IconPath), "."))
	if extension == "" {
		extension = "jpg"
	}
	mime, _, _ := strings.Cut(http.DetectContentType(contents), ";")
	return apiwrite.M("content_base64", base64.StdEncoding.EncodeToString(contents), "extension", extension, "mime", mime)
}

// links are the canvas links whose two resources both move.
func (e *exporter) links(environment *models.Environment, resources map[string][]*apiwrite.Record) []any {
	ends := map[string]*apiwrite.Map{}
	for kind, records := range resources {
		for _, r := range records {
			ends[morphKey(r.Model.Class, r.ID())] = apiwrite.M("kind", kind, "uuid", r.UUID())
		}
	}
	list := []any{}
	for _, link := range must(models.List[models.ResourceLink](e.Ctx, "id", "environment_id=$1", environment.ID)) {
		source, target := ends[morphKey(link.SourceType, link.SourceID)], ends[morphKey(link.TargetType, link.TargetID)]
		if source == nil || target == nil {
			// The canvas does not show a link to a resource that was deleted or moved to another environment.
			if e.inEnvironment(environment, link.SourceType, link.SourceID) && e.inEnvironment(environment, link.TargetType, link.TargetID) {
				e.leftOutLinks++
			}
			continue
		}
		list = append(list, apiwrite.M("uuid", link.UUID, "label", link.Label, "source", source, "target", target))
	}
	return list
}

func (e *exporter) inEnvironment(environment *models.Environment, class string, id int64) bool {
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		if model := apiwrite.ModelOf(kind); model.Class == class {
			return must(e.Exists(sqltext.Name(model.Table)+" WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL", id, environment.ID))
		}
	}
	return false
}

func morphKey(class string, id any) string { return class + "|" + apiwrite.String(id) }

func (e *exporter) runnerConfig() *apiwrite.Map {
	c := e.runner
	labels := c.Labels.Decode()
	if labels == nil {
		labels = []any{}
	}
	return apiwrite.M("uuid", c.UUID, "github_app_uuid", uuidOf[models.GithubApp](e, c.GitHubAppID), "labels", labels,
		"is_enabled", c.IsEnabled, "is_dedicated", c.IsDedicated, "allow_pull_requests", c.AllowPullRequests, "max_runners", c.MaxRunners,
		"docker_mode", c.DockerMode, "runner_image", c.RunnerImage, "cpu_limit", c.CPULimit, "memory_limit", c.MemoryLimit,
		"capacity_wait_timeout", c.CapacityWaitTimeout, "idle_timeout", c.IdleTimeout, "job_timeout", c.JobTimeout)
}

// destinationOf is the uuid of the destination, when it is on this server.
func (e *exporter) destinationOf(resource *apiwrite.Record) any {
	if uuid, ok := e.destinations[morphKey(resource.Text("destination_type"), resource.Raw("destination_id"))]; ok {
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
		source = apiwrite.M("type", origin.kind, "uuid", origin.UUID, "system_wide", origin.IsSystemWide)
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
		"private_key_uuid", uuidOf[models.PrivateKey](e, app.Raw("private_key_id")),
		"had_git_source", apiwrite.Filled(app.Raw("source_id")),
		"had_private_key", apiwrite.Filled(app.Raw("private_key_id")),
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

func (e *exporter) sharedVariables(where sqltext.SQL, args ...any) []any {
	return e.sharedPayloads(must(models.List[models.SharedEnvironmentVariable](e.Ctx, "id", where, args...)))
}

func (e *exporter) sharedPayloads(variables []*models.SharedEnvironmentVariable) []any {
	list := []any{}
	for _, variable := range variables {
		// The target creates these two itself.
		if slices.Contains([]string{"COOLIFY_SERVER_UUID", "COOLIFY_SERVER_NAME"}, variable.Key) {
			continue
		}
		list = append(list, apiwrite.M("key", variable.Key, "value", e.open(&variable.Value, "value", "shared environment variable "),
			"is_multiline", variable.IsMultiline, "is_literal", variable.IsLiteral, "is_shown_once", variable.IsShownOnce, "comment", variable.Comment))
	}
	return list
}

func (e *exporter) variables(resource *apiwrite.Record, and sqltext.SQL) []any {
	list := []any{}
	for _, variable := range must(models.List[models.EnvironmentVariable](e.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2"+and, resource.Model.Class, resource.ID())) {
		value, err := envvars.Value(e.Unit, variable)
		if err != nil {
			panic(stop{Problem("Cannot decrypt the variable " + variable.Key + ". This instance APP_KEY does not match the key that encrypted the data. Restore the original APP_KEY or save the value again.")})
		}
		list = append(list, apiwrite.M("uuid", variable.UUID, "key", variable.Key, "value", phpvalue.Plain(value),
			"is_literal", variable.IsLiteral, "is_multiline", variable.IsMultiline, "is_preview", variable.IsPreview, "is_production_value_copy", variable.IsProductionValueCopy,
			"is_runtime", variable.IsRuntime, "is_buildtime", variable.IsBuildtime, "is_shown_once", variable.IsShownOnce, "is_shared", envvars.IsReference(value),
			"is_required", variable.IsRequired, "uses_legacy_escaping", variable.UsesLegacyEscaping, "preserve_compose_null", variable.PreserveComposeNull,
			"comment", variable.Comment, "compose_services", variable.ComposeServices.Decode(), "order", variable.Order, "config_meta", variable.ConfigMeta.Decode(),
			"version", variable.Version))
	}
	return list
}

func (e *exporter) persistentStorages(resource *apiwrite.Record) []any {
	return each(morph[models.LocalPersistentVolume](e, "resource", "id", resource), func(volume *models.LocalPersistentVolume) *apiwrite.Map {
		return apiwrite.M("uuid", volume.UUID, "name", volume.Name, "mount_path", volume.MountPath, "host_path", volume.HostPath,
			"is_preview_suffix_enabled", volume.IsPreviewSuffixEnabled, "is_external", volume.IsExternal, "ignores_compose_driver_options", volume.IgnoresComposeDriverOptions,
			"standalone_sqlite_uuid", uuidOf[models.StandaloneSqlite](e, volume.StandaloneSqliteID))
	})
}

func (e *exporter) fileStorages(resource *apiwrite.Record) []any {
	return each(morph[models.LocalFileVolume](e, "resource", "id", resource), func(file *models.LocalFileVolume) *apiwrite.Map {
		return apiwrite.M("uuid", file.UUID, "fs_path", file.FsPath, "mount_path", file.MountPath, "content", e.open(file.Content, "content", "local file volume "+file.UUID),
			"is_directory", file.IsDirectory, "is_host_file", file.IsHostFile, "chown", file.Chown, "chmod", file.Chmod,
			"is_based_on_git", file.IsBasedOnGit, "is_preview_suffix_enabled", file.IsPreviewSuffixEnabled, "pending_initialization", file.PendingInitialization,
			"compose_status", file.ComposeStatus)
	})
}

func (e *exporter) tasks(resource *apiwrite.Record) []any {
	tasks := must(models.List[models.ScheduledTask](e.Ctx, "name", sqltext.Name(resource.Model.Type)+"_id=$1", resource.ID()))
	return each(tasks, func(task *models.ScheduledTask) *apiwrite.Map {
		return apiwrite.M("uuid", task.UUID, "name", task.Name, "command", task.Command, "frequency", task.Frequency, "container", task.Container,
			"timeout", task.Timeout, "use_shell", task.UseShell, "enabled", task.Enabled, "disabled_reason", task.DisabledReason)
	})
}

func (e *exporter) tags(resource *apiwrite.Record) []any {
	list := []any{}
	for _, tag := range must(models.TagsOf(e.Ctx, resource)) {
		list = append(list, apiwrite.M("uuid", tag.UUID, "name", tag.Name))
	}
	return list
}

// destinationsOf sets the storages of a backup schedule: the main one, and all selected ones with the main one first.
func (e *exporter) destinationsOf(out *apiwrite.Map, kind string, schedule *models.BackupScheduleColumns) {
	main := uuidOf[models.S3Storage](e, schedule.S3StorageID)
	uuids := []any{}
	selected := must(models.List[models.S3Storage](e.Ctx, "(id IS NOT DISTINCT FROM $2) DESC, name", "id=ANY($1)", e.selectedIDs(kind, schedule.ID), schedule.S3StorageID))
	for _, storage := range selected {
		uuids = append(uuids, storage.UUID)
	}
	if len(uuids) == 0 && main != nil {
		uuids = append(uuids, main)
	}
	out.Set("s3_storage_uuid", main)
	out.Set("s3_storage_uuids", uuids)
	out.Set("had_s3_storage", schedule.S3StorageID != nil)
}

func (e *exporter) databaseBackup(backup *models.ScheduledDatabaseBackup) *apiwrite.Map {
	out := apiwrite.M("uuid", backup.UUID, "description", backup.Description, "enabled", backup.Enabled, "save_s3", backup.SaveS3, "frequency", backup.Frequency,
		"databases_to_backup", backup.DatabasesToBackup, "dump_all", backup.DumpAll,
		"database_backup_retention_amount_locally", backup.DatabaseBackupRetentionAmountLocally,
		"database_backup_retention_days_locally", backup.DatabaseBackupRetentionDaysLocally,
		"database_backup_retention_max_storage_locally", apiwrite.Float(backup.DatabaseBackupRetentionMaxStorageLocally),
		"database_backup_retention_amount_s3", backup.DatabaseBackupRetentionAmountS3,
		"database_backup_retention_days_s3", backup.DatabaseBackupRetentionDaysS3,
		"database_backup_retention_max_storage_s3", apiwrite.Float(backup.DatabaseBackupRetentionMaxStorageS3),
		"timeout", backup.Timeout, "disable_local_backup", backup.DisableLocalBackup, "missing_backup_notification_days", backup.MissingBackupNotificationDays)
	e.destinationsOf(out, "database", &backup.BackupScheduleColumns)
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
			out := apiwrite.M("uuid", backup.UUID, "backupable_kind", kind, "backupable_uuid", volume.UUID(), "frequency", backup.Frequency,
				"enabled", backup.Enabled, "save_s3", backup.SaveS3, "disable_local_backup", backup.DisableLocalBackup, "stop_during_backup", backup.StopDuringBackup,
				"retention_amount_locally", backup.RetentionAmountLocally, "retention_days_locally", backup.RetentionDaysLocally,
				"retention_max_storage_locally", apiwrite.Float(backup.RetentionMaxStorageLocally),
				"retention_amount_s3", backup.RetentionAmountS3, "retention_days_s3", backup.RetentionDaysS3,
				"retention_max_storage_s3", apiwrite.Float(backup.RetentionMaxStorageS3),
				"timeout", backup.Timeout, "missing_backup_notification_days", backup.MissingBackupNotificationDays)
			e.destinationsOf(out, "volume", &backup.BackupScheduleColumns)
			list = append(list, out)
		}
	}
	return list
}

func (e *exporter) githubApp(app *models.GithubApp) *apiwrite.Map {
	owner := "github app " + app.UUID
	return apiwrite.M("uuid", app.UUID, "name", app.Name, "organization", app.Organization, "api_url", app.APIURL, "html_url", app.HTMLURL,
		"custom_user", app.CustomUser, "custom_port", app.CustomPort, "app_id", app.AppID, "installation_id", app.InstallationID,
		"installation_account", app.InstallationAccount, "client_id", app.ClientID, "client_secret", e.open(app.ClientSecret, "client_secret", owner),
		"webhook_secret", e.open(app.WebhookSecret, "webhook_secret", owner), "is_system_wide", false, "is_public", app.IsPublic,
		"contents", app.Contents, "metadata", app.Metadata, "pull_requests", app.PullRequests, "deployments", app.Deployments, "administration", app.Administration,
		"organization_self_hosted_runners", app.OrganizationSelfHostedRunners, "actions", app.Actions, "webhook_events", app.WebhookEvents.Decode(),
		"runner_group_id", app.RunnerGroupID, "private_key_uuid", uuidOf[models.PrivateKey](e, app.PrivateKeyID), "webhook_url_hint", "/webhooks/source/github/events")
}

func (e *exporter) gitlabApp(app *models.GitlabApp) *apiwrite.Map {
	owner := "gitlab app " + app.UUID
	return apiwrite.M("uuid", app.UUID, "name", app.Name, "organization", app.Organization, "api_url", app.APIURL, "html_url", app.HTMLURL,
		"custom_port", app.CustomPort, "custom_user", app.CustomUser, "is_system_wide", false, "is_public", app.IsPublic,
		"app_id", app.AppID, "app_secret", e.open(app.AppSecret, "app_secret", owner), "oauth_id", app.OAuthID, "client_id", app.ClientID,
		"client_secret", e.open(app.ClientSecret, "client_secret", owner), "access_token", e.open(app.AccessToken, "access_token", owner),
		"refresh_token", e.open(app.RefreshToken, "refresh_token", owner), "expires_at", app.ExpiresAt,
		"clone_access_token", e.open(app.CloneAccessToken, "clone_access_token", owner), "clone_refresh_token", e.open(app.CloneRefreshToken, "clone_refresh_token", owner),
		"clone_expires_at", app.CloneExpiresAt, "redirect_uri", app.RedirectUri,
		"group_name", app.GroupName, "public_key", app.PublicKey, "webhook_token", apiwrite.GitlabWebhookToken(e.Unit, phpvalue.Plain(app.WebhookToken)),
		"deploy_key_id", app.DeployKeyID, "private_key_uuid", uuidOf[models.PrivateKey](e, app.PrivateKeyID), "webhook_url_hint", "/webhooks/source/gitlab/events")
}

func (e *exporter) giteaApp(app *models.GiteaApp) *apiwrite.Map {
	owner := "gitea app " + app.UUID
	return apiwrite.M("uuid", app.UUID, "name", app.Name, "organization", app.Organization, "api_url", app.APIURL, "html_url", app.HTMLURL,
		"custom_port", app.CustomPort, "custom_user", app.CustomUser, "is_system_wide", false, "is_public", app.IsPublic,
		"client_id", app.ClientID, "client_secret", e.open(app.ClientSecret, "client_secret", owner), "access_token", e.open(app.AccessToken, "access_token", owner),
		"refresh_token", e.open(app.RefreshToken, "refresh_token", owner), "expires_at", app.ExpiresAt, "redirect_uri", app.RedirectUri,
		"webhook_secret", e.open(app.WebhookSecret, "webhook_secret", owner),
		"private_key_uuid", uuidOf[models.PrivateKey](e, app.PrivateKeyID), "webhook_url_hint", "/webhooks/source/gitea/events")
}

func (e *exporter) storage(storage *models.S3Storage) *apiwrite.Map {
	owner := "s3 storage " + storage.UUID
	return apiwrite.M("uuid", storage.UUID, "type", storage.Type, "name", storage.Name, "description", storage.Description, "region", storage.Region,
		"key", e.open(&storage.Key, "key", owner), "secret", e.open(&storage.Secret, "secret", owner), "bucket", storage.Bucket, "endpoint", storage.Endpoint,
		"use_path_style_endpoint", storage.UsePathStyleEndpoint, "private_key_uuid", uuidOf[models.PrivateKey](e, storage.PrivateKeyID),
		"sftp_host_key", storage.SftpHostKey, "skip_tls_verification", storage.SkipTLSVerification, "is_usable", storage.IsUsable)
}

func (e *exporter) dnsZone(zone *models.DnsProviderZone) *apiwrite.Map {
	return apiwrite.M("uuid", zone.UUID, "integration_token_uuid", uuidOf[models.IntegrationToken](e, zone.IntegrationTokenID),
		"provider_zone_id", zone.ProviderZoneID, "name", zone.Name, "account_id", zone.AccountID, "account_name", zone.AccountName)
}

// dnsRecords are the managed records that only resources of the server use. This instance keeps a record that another resource also uses.
type dnsRecords struct {
	*exporter
	records    []*models.ManagedDnsRecord
	resources  map[string]*apiwrite.Map // Class|id => kind and uuid. Nil for a deleted preview.
	references map[int64][]*models.ManagedDnsRecordReference
	zoneByID   map[int64]*models.DnsProviderZone // The zone of each record.
}

func (e *exporter) dnsRecords() *dnsRecords {
	d := &dnsRecords{exporter: e, resources: map[string]*apiwrite.Map{}, references: map[int64][]*models.ManagedDnsRecordReference{},
		zoneByID: map[int64]*models.DnsProviderZone{}}
	add := func(record *apiwrite.Record, kind string) {
		d.resources[morphKey(record.Model.Class, record.ID())] = apiwrite.M("kind", kind, "uuid", record.UUID())
	}
	// The server owns the record of its Cloudflare tunnel.
	d.resources[morphKey(apiwrite.ModelOf("server").Class, e.server.ID)] = apiwrite.M("kind", "server", "uuid", e.server.UUID)
	for _, application := range e.applications {
		add(application, "application")
		for _, preview := range must(e.ListTrashed("application_preview", "id", "application_id=$1", application.ID())) {
			add(preview, "preview")
			if preview.Raw("deleted_at") != nil {
				d.resources[morphKey(preview.Model.Class, preview.ID())] = nil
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
	for _, record := range must(models.List[models.ManagedDnsRecord](e.Ctx, "name",
		"id IN (SELECT managed_dns_record_id FROM managed_dns_record_references WHERE resource_type||'|'||resource_id=ANY($1))", keys)) {
		zone := find[models.DnsProviderZone](e, record.DNSProviderZoneID)
		ofTeam := func(token int64) bool {
			return must(models.ExistsOwned[models.IntegrationToken](e.Ctx, e.team, "id=$2", token))
		}
		if record.TeamID != e.team || !ofTeam(record.IntegrationTokenID) || zone == nil || !ofTeam(zone.IntegrationTokenID) {
			e.warnings = append(e.warnings, "DNS record "+record.Name+" is not transferred, because its DNS provider token belongs to another team. The target instance does not manage it.")
			continue
		}
		references := must(models.List[models.ManagedDnsRecordReference](e.Ctx, "id", "managed_dns_record_id=$1", record.ID))
		shared, live := false, false
		for _, reference := range references {
			resource, moves := d.resources[morphKey(reference.ResourceType, reference.ResourceID)]
			shared, live = shared || !moves, live || resource != nil
		}
		switch {
		case shared:
			e.warnings = append(e.warnings, "DNS record "+record.Name+" stays managed by this instance, because a resource that is not transferred also uses it. The target instance does not update or delete it.")
		case live:
			d.records = append(d.records, record)
			d.references[record.ID] = references
			d.zoneByID[record.ID] = zone
		}
	}
	return d
}

func (d *dnsRecords) zones() []*models.DnsProviderZone {
	list := []*models.DnsProviderZone{}
	for _, record := range d.records {
		list = append(list, d.zoneByID[record.ID])
	}
	return unique(list, func(zone *models.DnsProviderZone) int64 { return zone.ID })
}

func (d *dnsRecords) record(record *models.ManagedDnsRecord) *apiwrite.Map {
	references := []any{}
	for _, reference := range d.references[record.ID] {
		if resource := d.resources[morphKey(reference.ResourceType, reference.ResourceID)]; resource != nil {
			references = append(references, resource)
		}
	}
	return apiwrite.M("uuid", record.UUID, "integration_token_uuid", uuidOf[models.IntegrationToken](d.exporter, record.IntegrationTokenID),
		"dns_provider_zone_uuid", d.zoneByID[record.ID].UUID, "provider_record_id", record.ProviderRecordID, "type", record.Type, "name", record.Name,
		"content", record.Content, "owned", record.Owned, "ownership_comment", dns.OwnershipComment(record.UUID), "references", references)
}

func (e *exporter) integrationTokens(d *dnsRecords) []*models.IntegrationToken {
	list := []int64{}
	if id := e.settings.CloudflareTunnelIntegrationTokenID; id != nil {
		list = append(list, *id)
	}
	for _, resource := range e.resources() {
		for _, link := range morph[models.SecretManagerLink](e, "resourceable", "id", resource) {
			list = append(list, link.IntegrationTokenID)
		}
	}
	for _, record := range d.records {
		list = append(list, record.IntegrationTokenID, d.zoneByID[record.ID].IntegrationTokenID)
	}
	tokens := []*models.IntegrationToken{}
	for _, id := range list {
		if id != 0 {
			tokens = append(tokens, owned[models.IntegrationToken](e, "integration token", id))
		}
	}
	return unique(tokens, func(token *models.IntegrationToken) int64 { return token.ID })
}

func (e *exporter) secretLinks(resource *apiwrite.Record) []any {
	return each(morph[models.SecretManagerLink](e, "resourceable", "name", resource), func(link *models.SecretManagerLink) *apiwrite.Map {
		return apiwrite.M("uuid", link.UUID, "name", link.Name, "integration_token_uuid", uuidOf[models.IntegrationToken](e, link.IntegrationTokenID),
			"settings", link.Settings.Decode())
	})
}

func (e *exporter) certificates() []any {
	kinds := map[string]string{}
	for _, kind := range slices.Concat([]string{"application", "service", "service_application", "service_database", "application_preview"}, apiwrite.Databases) {
		kinds[apiwrite.ModelOf(kind).Class] = kind
	}
	certificates := must(models.List[models.SslCertificate](e.Ctx, "id", "server_id=$1", e.server.ID))
	return each(certificates, func(certificate *models.SslCertificate) *apiwrite.Map {
		var kind, uuid any
		if model, ok := kinds[phpvalue.OrEmpty(certificate.ResourceType)]; ok && apiwrite.Bool(certificate.ResourceID) {
			if resource := first(e.list(model, "id", "id=$1", certificate.ResourceID)); resource != nil {
				uuid, kind = resource.UUID(), model
				if model != "application" && model != "service" {
					kind = strings.TrimPrefix(resource.Model.Class, `App\Models\`)
				}
			}
		}
		return apiwrite.M("ssl_certificate", e.open(&certificate.SSLCertificate, "ssl_certificate", "ssl certificate "),
			"ssl_private_key", e.open(&certificate.SSLPrivateKey, "ssl_private_key", "ssl certificate "),
			"configuration_dir", certificate.ConfigurationDir, "mount_path", certificate.MountPath, "common_name", certificate.CommonName,
			"subject_alternative_names", certificate.SubjectAlternativeNames.Decode(), "valid_until", phptime.ISO(certificate.ValidUntil),
			"is_ca_certificate", certificate.IsCACertificate, "resource_kind", kind, "resource_uuid", uuid)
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
	list, ofServer, server := []any{}, false, apiwrite.ModelOf("server").Class
	for _, policy := range e.list("image_scan_policy", "id", "scope_type=$1 AND scope_id=$2 OR scope_type=$3 AND scope_id=ANY($4)",
		server, e.server.ID, apiwrite.ModelOf("application").Class, ids(e.applications)) {
		isServer := policy.Text("scope_type") == server
		out := apiwrite.M("scope_kind", "application", "scope_uuid", uuids[apiwrite.Int(policy.Raw("scope_id"))])
		if isServer {
			ofServer = true
			out = apiwrite.M("scope_kind", "server", "scope_uuid", e.server.UUID)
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
		out := apiwrite.M("scope_kind", "server", "scope_uuid", e.server.UUID)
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
			resources[morphKey(r.Model.Class, r.ID())] = [2]string{kind, r.UUID()}
		}
	}
	add(e.applications, "application")
	add(e.databases, "database")
	for _, service := range e.services {
		add(e.parts("service_application", service), "service_application")
		add(e.parts("service_database", service), "service_database")
	}
	list := []any{}
	for _, ignore := range must(models.ListOwned[models.ImageScanIgnore](e.Ctx, e.team, "id", "resource_type IS NOT NULL")) {
		resource, ok := resources[morphKey(phpvalue.OrEmpty(ignore.ResourceType), ignore.ResourceID)]
		if !ok {
			continue
		}
		var expires any
		if ignore.ExpiresAt != nil {
			expires = phptime.ISO(*ignore.ExpiresAt)
		}
		list = append(list, apiwrite.M("resource_kind", resource[0], "resource_uuid", resource[1], "vulnerability_id", ignore.VulnerabilityID,
			"package", ignore.Package, "reason", ignore.Reason, "expires_at", expires))
	}
	return list
}
