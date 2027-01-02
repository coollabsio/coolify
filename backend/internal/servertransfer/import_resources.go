package servertransfer

import (
	"fmt"
	"regexp"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/secretmanager"
	"app/internal/sqltext"
	"app/models"
)

// uuidExists checks the tables of all resource types: a resource is found by its uuid alone, whatever its type.
func (i *importer) uuidExists(uuid string) bool {
	for _, kind := range append([]string{"application", "service", "service_application", "service_database"}, apiwrite.Databases...) {
		if must(i.Exists(sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE uuid=$1", uuid)) {
			return true
		}
	}
	return false
}

// resourceUUID keeps the uuid of a resource. Its containers are found by it, so adopt mode stops when the uuid is taken.
func (i *importer) resourceUUID(payload *apiwrite.Map, label string) string {
	uuid := i.wanted(payload)
	if !i.uuidExists(uuid) {
		return uuid
	}
	if i.Adopt {
		panic(stop{invalid("bundle", fmt.Sprintf("The %[1]s UUID %[2]s cannot be used on this instance. Adopt mode needs the same UUID to keep the running containers. If you deleted the %[1]s on this instance, delete it permanently first.", label, uuid))})
	}
	return must(apiwrite.NewPublicID())
}

// columns are the attributes of a payload that this instance has a column for.
func columns(kind string, attributes any, without ...string) *apiwrite.Map {
	out, sent := apiwrite.M(), asMap(attributes)
	for _, field := range sent.Keys() {
		if decisionOf(kind).has(field) && !slices.Contains(without, field) {
			out.Set(field, sent.Get(field))
		}
	}
	return out
}

// place sets where a resource belongs, and its status: adopt mode keeps the one of the running containers.
func (i *importer) place(attributes *apiwrite.Map, payload *apiwrite.Map, uuid string, environment *models.Environment) {
	destination := i.destination(payload.Get("destination_uuid"))
	attributes.Set("uuid", uuid)
	attributes.Set("environment_id", environment.ID)
	attributes.Set("destination_id", destination.ID())
	attributes.Set("destination_type", destination.Model.Class)
}

func (i *importer) status(value any) any {
	if i.Adopt {
		return or(value, "exited")
	}
	return "exited"
}

func pick(values *apiwrite.Map, names ...string) *apiwrite.Map {
	out := apiwrite.M()
	for _, name := range names {
		if values.Has(name) {
			out.Set(name, values.Get(name))
		}
	}
	return out
}

// keepParser undoes the created hook, which gives a new resource the newest Compose parser. The parser names the volumes
// and domains.
func (i *importer) keepParser(record *apiwrite.Record, attributes *apiwrite.Map) {
	if version := attributes.Get("compose_parsing_version"); apiwrite.Bool(version) {
		check1(record.Set("compose_parsing_version", version))
		check1(i.SaveQuietly(record))
	}
}

var gitLabels = map[string]string{"github_app": "GitHub App", "gitlab_app": "GitLab App", "gitea_app": "Gitea App"}

func (i *importer) application(payload *apiwrite.Map, environment *models.Environment) {
	uuid := i.resourceUUID(payload, "application")
	attributes := columns("application", payload.Get("attributes"), "id", "environment_id", "destination_id", "destination_type", "source_id", "source_type", "private_key_id")
	// A bundle without the flag is from a version whose health check did not check the text.
	if !flag(payload, "checks_health_check_response_text", false) {
		attributes.Set("health_check_response_text", nil)
	}
	i.place(attributes, payload, uuid, environment)
	name := apiwrite.String(get(attributes, "name", uuid))

	source := payload.Get("source")
	kind, _ := phpvalue.At(source, "type").(string)
	var app *apiwrite.Record
	if gitLabels[kind] != "" && apiwrite.Filled(phpvalue.At(source, "uuid")) {
		app = i.gitApp(kind, apiwrite.String(phpvalue.At(source, "uuid")))
	}
	if app != nil {
		attributes.Set("source_type", app.Model.Class)
		attributes.Set("source_id", app.ID())
	}
	missing := flag(payload, "had_git_source", false) && app == nil
	if missing || phpvalue.At(source, "system_wide") == true {
		i.gitSources = append(i.gitSources, uuid)
	}
	if missing {
		label := gitLabels[kind]
		if label == "" {
			label = "git source"
		}
		i.warn("Application %s: its %s was not found on this instance; set the source again.", name, label)
	}
	if key := i.keyID(payload); key != nil {
		attributes.Set("private_key_id", key)
	} else if flag(payload, "had_private_key", false) {
		i.warn("Application %s: its private key was not found on this instance; select the private key again.", name)
	}
	attributes.Set("status", i.status(attributes.Get("status")))

	application := i.New("application")
	check1(application.Fill(onlyFillable("application", attributes)))
	// Maintenance mode and the coolify.json key are not fillable.
	check1(application.Fill(pick(attributes, "is_maintenance_enabled", "maintenance_page", "config_key")))
	check1(i.Save(application))
	i.keepParser(application, attributes)
	// The application gets only the variables of the bundle, not the default ones of a new application.
	must(i.Tx.ExecContext(i.Ctx, "DELETE FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2", application.Model.Class, application.ID()))
	if sent := asMap(payload.Get("settings")); sent.Len() > 0 {
		if settings := i.find("application_setting", "application_id=$1", application.ID()); settings != nil {
			// The is_static mutator sets the port of a static application to 80, and the user can have changed it after that.
			ports := application.Get("ports_exposes")
			values := onlyFillable("application_setting", sent)
			values.Delete("application_id")
			check1(settings.Fill(values))
			check1(i.Save(settings))
			check1(i.Refresh(application))
			check1(application.Set("ports_exposes", ports))
			check1(i.SaveQuietly(application))
		}
	}
	i.variables(payload.Get("environment_variables"), application, false)
	i.variables(payload.Get("environment_variables_preview"), application, true)
	i.volumes(payload.Get("persistent_storages"), application)
	i.files(payload.Get("file_storages"), application)
	i.tasks(payload.Get("scheduled_tasks"), application)
	i.tags(payload.Get("tags"), application)
	i.previews(items(payload.Get("previews")), application)
	i.secretLinks(payload, application, "Application "+name)
	for _, database := range items(payload.Get("databases")) {
		i.serviceDatabase(database.Map, application)
	}
	i.remember("application", apiwrite.String(get(payload, "uuid", uuid)), application)
	i.count("applications", 1)
	i.count("previews", asMap(payload.Get("previews")).Len())
}

// databaseKind is the model of a database, or empty for an unknown type.
func databaseKind(payload *apiwrite.Map) string {
	class := apiwrite.String(get(payload, "type", "StandalonePostgresql"))
	at := slices.IndexFunc(apiwrite.Databases, func(kind string) bool { return apiwrite.ModelOf(kind).Class == `App\Models\`+class })
	if at < 0 {
		return ""
	}
	return apiwrite.Databases[at]
}

func (i *importer) database(payload *apiwrite.Map, environment *models.Environment) {
	kind := databaseKind(payload)
	if kind == "" {
		panic(stop{Problem("Unsupported database type: " + apiwrite.String(payload.Get("type")))})
	}
	uuid := i.resourceUUID(payload, "database")
	attributes := columns(kind, payload.Get("attributes"), "id", "environment_id", "destination_id", "destination_type")
	i.place(attributes, payload, uuid, environment)
	attributes.Set("status", i.status(attributes.Get("status")))
	database := i.New(kind)
	check1(database.Fill(attributes))
	// The created hook makes default volumes, but the bundle has the real ones.
	check1(i.SaveQuietly(database))

	i.variables(payload.Get("environment_variables"), database, false)
	i.volumes(payload.Get("persistent_storages"), database)
	i.files(payload.Get("file_storages"), database)
	i.tags(payload.Get("tags"), database)
	i.databaseBackups(payload.Get("scheduled_backups"), database)
	i.secretLinks(payload, database, "Database "+database.Text("name"))
	i.remember("database", apiwrite.String(get(payload, "uuid", uuid)), database)
	i.count("databases", 1)
}

func (i *importer) service(payload *apiwrite.Map, environment *models.Environment) {
	uuid := i.resourceUUID(payload, "service")
	attributes := columns("service", payload.Get("attributes"), "id", "environment_id", "destination_id", "destination_type", "server_id")
	i.place(attributes, payload, uuid, environment)
	attributes.Set("server_id", i.server.ID)
	service := i.New("service")
	check1(service.Fill(onlyFillable("service", attributes)))
	// Maintenance mode, the switch for the default variables and the coolify.json fields are not fillable.
	check1(service.Fill(pick(attributes, "is_maintenance_enabled", "maintenance_page", "include_coolify_default_variables", "config_key", "config_meta")))
	check1(i.Save(service))
	i.keepParser(service, attributes)

	i.variables(payload.Get("environment_variables"), service, false)
	i.tasks(payload.Get("scheduled_tasks"), service)
	i.tags(payload.Get("tags"), service)
	i.secretLinks(payload, service, "Service "+service.Text("name"))
	for _, sent := range items(payload.Get("applications")) {
		application := i.part("service_application", "service-app", sent.Map, service)
		i.variables(sent.Get("environment_variables"), application, false)
		i.volumes(sent.Get("persistent_storages"), application)
		i.files(sent.Get("file_storages"), application)
	}
	for _, sent := range items(payload.Get("databases")) {
		i.serviceDatabase(sent.Map, service)
	}
	i.remember("service", apiwrite.String(get(payload, "uuid", uuid)), service)
	i.count("services", 1)
}

// part imports a container of a service, or a database of a Compose application.
func (i *importer) part(kind, fallback string, payload *apiwrite.Map, owner *apiwrite.Record) *apiwrite.Record {
	uuid := i.wanted(payload)
	if i.uuidExists(uuid) {
		uuid = must(apiwrite.NewPublicID())
	}
	without := []string{"id", "service_id", "application_id", "created_at", "updated_at", "deleted_at"}
	sent := payload.Get("attributes")
	if asMap(sent).Len() == 0 {
		// Older bundles have the attributes in the payload itself.
		sent, without = payload, append(without, "uuid")
	}
	attributes := columns(kind, sent, without...)
	attributes.Set(owner.Model.Type+"_id", owner.ID())
	attributes.Set("name", or(attributes.Get("name"), or(payload.Get("name"), fallback)))
	status := any("exited:unhealthy")
	if i.Adopt {
		status = or(attributes.Get("status"), or(payload.Get("status"), "running:unknown"))
	}
	attributes.Set("status", status)
	part := i.create(kind, uuid, attributes)
	i.remember(kind, apiwrite.String(get(payload, "uuid", uuid)), part)
	return part
}

func (i *importer) serviceDatabase(payload *apiwrite.Map, owner *apiwrite.Record) {
	database := i.part("service_database", "service-db", payload, owner)
	i.volumes(payload.Get("persistent_storages"), database)
	i.files(payload.Get("file_storages"), database)
	i.databaseBackups(payload.Get("scheduled_backups"), database)
}

// variables imports environment variables. An older source can have the same key twice, and Docker Compose uses the last.
func (i *importer) variables(list any, resource *apiwrite.Record, preview bool) {
	last := apiwrite.M()
	for _, variable := range items(list) {
		scope := "production:"
		if preview || flag(variable.Map, "is_preview", false) {
			scope = "preview:"
		}
		last.Set(scope+apiwrite.String(variable.Get("key")), variable.Map)
	}
	for _, name := range last.Keys() {
		variable := last.Get(name).(*apiwrite.Map)
		record := i.New("environment_variable")
		// The mutator refuses names that only older versions accepted, such as my-var.
		record.SetRaw("key", apiwrite.String(variable.Get("key")))
		values := fields(variable, "value", "config_meta", "comment", "compose_services", "order")
		values.Set("is_preview", preview || flag(variable, "is_preview", false))
		for _, field := range []string{"is_literal", "is_multiline", "is_production_value_copy", "is_shown_once", "is_shared", "is_required", "preserve_compose_null"} {
			values.Set(field, flag(variable, field, false))
		}
		// The values of older bundles use the old escaping.
		for _, field := range []string{"is_runtime", "is_buildtime", "uses_legacy_escaping"} {
			values.Set(field, flag(variable, field, true))
		}
		if apiwrite.Filled(variable.Get("version")) {
			values.Set("version", apiwrite.String(variable.Get("version")))
		}
		values.Set("resourceable_type", resource.Model.Class)
		values.Set("resourceable_id", resource.ID())
		values.Set("uuid", i.kept("environment_variable", variable))
		check1(record.Fill(values))
		check1(i.SaveQuietly(record))
	}
}

// kept is the uuid of the bundle for records that keep it in every mode, or a new one when it is taken.
func (i *importer) kept(kind string, payload *apiwrite.Map) string {
	uuid := ""
	if apiwrite.Filled(payload.Get("uuid")) {
		uuid = apiwrite.String(payload.Get("uuid"))
	}
	return i.freeUUID(kind, uuid, 0)
}

func (i *importer) volumes(list any, resource *apiwrite.Record) {
	for _, sent := range items(list) {
		values := fields(sent.Map, "name", "mount_path", "host_path")
		values.Set("is_preview_suffix_enabled", flag(sent.Map, "is_preview_suffix_enabled", false))
		// An existing Docker volume that Coolify mounts. This instance must not create or delete it either.
		values.Set("is_external", flag(sent.Map, "is_external", false))
		// A bundle without the flag is from a version that created the volumes without driver options.
		values.Set("ignores_compose_driver_options", flag(sent.Map, "ignores_compose_driver_options", true))
		values.Set("resource_type", resource.Model.Class)
		values.Set("resource_id", resource.ID())
		volume := i.create("local_persistent_volume", i.kept("local_persistent_volume", sent.Map), values)
		i.rememberVolume(sent.Map, volume)
		if apiwrite.Filled(sent.Get("standalone_sqlite_uuid")) {
			i.sqlite = append(i.sqlite, sqliteLink{volume, apiwrite.String(sent.Get("standalone_sqlite_uuid"))})
		}
	}
}

func (i *importer) rememberVolume(payload *apiwrite.Map, volume *apiwrite.Record) {
	i.remember("volume", volume.UUID(), volume)
	if apiwrite.Filled(payload.Get("uuid")) {
		i.remember("volume", apiwrite.String(payload.Get("uuid")), volume)
	}
}

// linkSqliteVolumes connects the volumes to the SQLite database whose data they mount.
func (i *importer) linkSqliteVolumes() {
	// These warnings come before the other ones of the import.
	others := slices.Clone(i.warnings[i.sent:])
	i.warnings = i.warnings[:i.sent]
	defer func() { i.warnings = append(i.warnings, others...) }()
	for _, link := range i.sqlite {
		database := i.made["database"][link.database]
		if database == nil || database.Model.Type != "standalone_sqlite" {
			i.warn("Volume %s mounts a SQLite database that is not part of this transfer. Coolify does not protect it when that database or its applications are deleted.", link.volume.Text("name"))
			continue
		}
		check1(link.volume.Set("standalone_sqlite_id", database.ID()))
		check1(i.Save(link.volume))
	}
}

var (
	fileOwner = regexp.MustCompile(`\A(?:[A-Za-z_][A-Za-z0-9_.-]*|[0-9]+)(?::(?:[A-Za-z_][A-Za-z0-9_.-]*|[0-9]+))?\z`)
	fileMode  = regexp.MustCompile(`\A[0-7]{3,4}\z`)
)

func (i *importer) files(list any, resource *apiwrite.Record) {
	for _, sent := range items(list) {
		path, ok := sent.Get("fs_path").(string)
		if !ok {
			panic(stop{Problem("Invalid imported file storage path.")})
		}
		hostFile := flag(sent.Map, "is_host_file", false)
		if hostFile {
			var err error
			if path, err = dockerconf.HostFilePath(path, "imported host file source path"); err != nil {
				panic(stop{Problem(err.Error())})
			}
		}
		for _, check := range []struct {
			field, name string
			pattern     *regexp.Regexp
		}{{"chown", "owner", fileOwner}, {"chmod", "mode", fileMode}} {
			if text, ok := sent.Get(check.field).(string); apiwrite.Filled(sent.Get(check.field)) && (!ok || !check.pattern.MatchString(text)) {
				panic(stop{Problem("Invalid imported file " + check.name + ".")})
			}
		}
		values := fields(sent.Map, "mount_path", "content", "chown", "chmod")
		values.Set("fs_path", path)
		values.Set("is_host_file", hostFile)
		for _, field := range []string{"is_directory", "is_based_on_git", "is_preview_suffix_enabled", "pending_initialization"} {
			values.Set(field, flag(sent.Map, field, false))
		}
		if status, _ := sent.Get("compose_status").(string); status == "active" || status == "detached" {
			values.Set("compose_status", status)
		}
		values.Set("resource_type", resource.Model.Class)
		values.Set("resource_id", resource.ID())
		values.Set("uuid", i.kept("local_file_volume", sent.Map))
		file := i.New("local_file_volume")
		check1(file.Fill(values))
		check1(i.SaveQuietly(file))
		i.rememberVolume(sent.Map, file)
	}
}

func (i *importer) tasks(list any, resource *apiwrite.Record) {
	for _, sent := range items(list) {
		values := fields(sent.Map, "name", "command", "frequency", "container", "timeout", "disabled_reason")
		values.Set("use_shell", flag(sent.Map, "use_shell", true))
		values.Set("enabled", flag(sent.Map, "enabled", true))
		values.Set("team_id", i.Team)
		values.Set(resource.Model.Type+"_id", resource.ID())
		i.create("scheduled_task", i.kept("scheduled_task", sent.Map), values)
	}
}

func (i *importer) tags(list any, resource *apiwrite.Record) {
	for _, sent := range items(list) {
		name := tagName(sent.Get("name"))
		if name == "" {
			continue
		}
		tag := must(models.FirstOwned[models.Tag](i.Ctx, i.Team, "id", "name=$2", name))
		if tag == nil {
			tag = must(models.Create[models.Tag](i.Ctx, apiwrite.M("uuid", i.kept("tag", sent.Map), "name", name, "team_id", i.Team)))
		}
		must(i.Tx.ExecContext(i.Ctx, `INSERT INTO taggables (tag_id,taggable_id,taggable_type) SELECT $1,$2,$3::text
 WHERE NOT EXISTS (SELECT 1 FROM taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3)`, tag.ID, resource.ID(), resource.Model.Class))
	}
}

// storages are the imported storages of a backup schedule, primary first. Older bundles have only the primary one.
func (i *importer) storages(backup *apiwrite.Map, of string) (ids []int64, primary any) {
	ids = []int64{}
	for _, uuid := range append([]any{backup.Get("s3_storage_uuid")}, phpvalue.ArrayItems(backup.Get("s3_storage_uuids"))...) {
		text, _ := uuid.(string)
		if storage := i.made["s3_storage"][text]; storage != nil && !slices.Contains(ids, storage.ID()) {
			ids = append(ids, storage.ID())
		}
	}
	if len(ids) > 0 {
		return ids, ids[0]
	}
	switch {
	case !flag(backup, "had_s3_storage", false):
	case flag(backup, "save_s3", false):
		i.warn("Backup of %s: S3 upload was turned off because its S3 storage was not found.", of)
	default:
		i.warn("Backup of %s: its S3 storage was not found; select it again.", of)
	}
	return ids, nil
}

// schedule imports the backup schedule of a database or a volume, with all its storages.
func (i *importer) schedule(kind string, payload *apiwrite.Map, ids []int64, primary any, values *apiwrite.Map) {
	values.Set("team_id", i.Team)
	values.Set("enabled", flag(payload, "enabled", true))
	values.Set("save_s3", flag(payload, "save_s3", false) && primary != nil)
	values.Set("disable_local_backup", flag(payload, "disable_local_backup", false))
	values.Set("missing_backup_notification_days", apiwrite.Int(payload.Get("missing_backup_notification_days")))
	values.Set("s3_storage_id", primary)
	backup := i.create(kind, i.kept(kind, payload), values)
	for _, id := range ids {
		must(i.Tx.ExecContext(i.Ctx, "INSERT INTO "+sqltext.Name(kind)+"_s3_storage ("+sqltext.Name(kind)+"_id,s3_storage_id,created_at,updated_at) VALUES ($1,$2,$3,$3)",
			backup.ID(), id, i.Now().UTC().Format(time.DateTime)))
	}
}

func (i *importer) databaseBackups(list any, database *apiwrite.Record) {
	for _, sent := range items(list) {
		ids, primary := i.storages(sent.Map, "database "+database.Text("name"))
		values := fields(sent.Map, "description", "frequency", "databases_to_backup", "database_backup_retention_days_locally",
			"database_backup_retention_max_storage_locally", "database_backup_retention_amount_s3", "database_backup_retention_days_s3",
			"database_backup_retention_max_storage_s3", "timeout")
		values.Set("database_backup_retention_amount_locally", get(sent.Map, "database_backup_retention_amount_locally", int64(0)))
		values.Set("dump_all", flag(sent.Map, "dump_all", false))
		values.Set("database_type", database.Model.Class)
		values.Set("database_id", database.ID())
		i.schedule("scheduled_database_backup", sent.Map, ids, primary, values)
	}
}

func (i *importer) volumeBackups(list []any) {
	for _, value := range list {
		payload := asMap(value)
		volume := i.made["volume"][apiwrite.String(payload.Get("backupable_uuid"))]
		if volume == nil {
			continue
		}
		label := volume.Text("mount_path")
		if volume.Get("name") != nil {
			label = volume.Text("name")
		}
		ids, primary := i.storages(payload, "volume "+label)
		values := fields(payload, "frequency", "retention_amount_locally", "retention_days_locally", "retention_max_storage_locally", "retention_amount_s3",
			"retention_days_s3", "retention_max_storage_s3", "timeout")
		values.Set("backupable_type", volume.Model.Class)
		values.Set("backupable_id", volume.ID())
		values.Set("stop_during_backup", flag(payload, "stop_during_backup", false))
		i.schedule("scheduled_volume_backup", payload, ids, primary, values)
		i.count("volume_backups", 1)
	}
}

// secretLinks imports the secret manager sources of a resource. Older bundles have one link, the default source.
func (i *importer) secretLinks(payload *apiwrite.Map, resource *apiwrite.Record, label string) {
	links := payload.Get("secret_manager_links")
	if !phpvalue.IsArray(links) {
		links = []any{payload.Get("secret_manager_link")}
	}
	for _, link := range items(links) {
		name := get(link.Map, "name", secretmanager.Default)
		if !secretmanager.ValidSource(name) {
			i.warn("%s: a secret manager source has an invalid name and was skipped; link it again.", label)
			continue
		}
		token := i.tokenID(link.Get("integration_token_uuid"), label+": its secret manager token was not found on this instance; link the secret manager source again.")
		if token == nil {
			continue
		}
		if !must(i.Exists(`integration_tokens t WHERE t.id=$1 AND t.team_id=$2 AND
 (NOT t.restrict_to_environments OR EXISTS (SELECT 1 FROM environment_integration_token g
 WHERE g.integration_token_id=t.id AND g.environment_id=$3))`, token, i.Team, resource.Raw("environment_id"))) {
			i.warn("%s: a secret manager token is unavailable in the destination environment.", label)
			continue
		}
		i.create("secret_manager_link", i.kept("secret_manager_link", link.Map), apiwrite.M("resourceable_type", resource.Model.Class, "resourceable_id", resource.ID(),
			"name", name, "integration_token_id", token, "settings", link.Get("settings")))
	}
}

// ofTeam tells if the application of a preview belongs to the team, also when it is deleted.
func (i *importer) ofTeam(preview *apiwrite.Record) bool {
	return must(i.Exists("applications a JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id WHERE a.id=$1 AND p.team_id=$2",
		preview.Raw("application_id"), i.Team))
}

func (i *importer) previews(list []item, application *apiwrite.Record) {
	trashed := func(where sqltext.SQL, args ...any) []*apiwrite.Record {
		return must(i.ListTrashed("application_preview", "id", where, args...))
	}
	for _, sent := range list {
		uuid, pullRequest := i.wanted(sent.Map), sent.Get("pull_request_id")
		// A deleted application, for example of the archive that this import replaces, leaves its previews behind.
		for _, orphan := range trashed("(uuid=$1 OR fqdn=$2) AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.id=application_id)", uuid, sent.Get("fqdn")) {
			must(models.DeleteWhere[models.LocalPersistentVolume](i.Ctx, "resource_type=$1 AND resource_id=$2", orphan.Model.Class, orphan.ID()))
			must(i.Tx.ExecContext(i.Ctx, "DELETE FROM application_previews WHERE id=$1", orphan.ID()))
		}
		preview := first(trashed("uuid=$1", uuid))
		if preview != nil && !i.ofTeam(preview) {
			panic(stop{invalid("previews", "An imported preview UUID cannot be used on this instance.")})
		}
		if preview == nil && pullRequest != nil {
			preview = first(trashed("application_id=$1 AND pull_request_id=$2", application.ID(), apiwrite.Int(pullRequest)))
		}
		except := int64(0)
		if preview != nil {
			except = preview.ID()
		}
		// A domain is unique on the instance, so only a preview of the team can lose it.
		if fqdn := sent.Get("fqdn"); apiwrite.Filled(fqdn) {
			conflicts := trashed("fqdn=$1 AND id<>$2", apiwrite.String(fqdn), except)
			if slices.ContainsFunc(conflicts, func(conflict *apiwrite.Record) bool { return !i.ofTeam(conflict) }) {
				panic(stop{invalid("previews", "An imported preview domain conflicts with a preview outside the target team.")})
			}
			for _, conflict := range conflicts {
				check1(conflict.Set("fqdn", nil))
				check1(i.SaveQuietly(conflict))
			}
		}
		values := fields(sent.Map, "pull_request_id", "pull_request_issue_comment_id", "fqdn", "git_type", "docker_compose_domains", "docker_registry_image_tag",
			"domain_port_overrides", "pending_approval_commit", "approved_commit", "approved_at")
		values.Set("application_id", application.ID())
		values.Set("pull_request_html_url", or(sent.Get("pull_request_html_url"), ""))
		values.Set("status", i.status(sent.Get("status")))
		values.Set("max_restart_count", apiwrite.Int(sent.Get("max_restart_count")))
		values.Set("is_fork_pull_request", nil)
		if sent.Get("is_fork_pull_request") != nil {
			values.Set("is_fork_pull_request", flag(sent.Map, "is_fork_pull_request", false))
		}
		values.Set("keeps_production_values", flag(sent.Map, "keeps_production_values", false))
		values.Set("is_same_repository", flag(sent.Map, "is_same_repository", false))
		created := preview == nil
		if created {
			preview = i.create("application_preview", uuid, values)
		} else {
			if preview.Raw("deleted_at") != nil {
				check1(preview.Set("deleted_at", nil))
				check1(i.Save(preview))
			}
			check1(preview.Fill(values))
			if i.Preserve && apiwrite.Filled(sent.Get("uuid")) {
				check1(preview.Set("uuid", uuid))
			}
			check1(i.Save(preview))
		}
		i.remember("preview", apiwrite.String(get(sent.Map, "uuid", preview.UUID())), preview)
		// A second import of the same preview keeps its volumes.
		if created || !must(models.Exists[models.LocalPersistentVolume](i.Ctx, "resource_type=$1 AND resource_id=$2", preview.Model.Class, preview.ID())) {
			i.volumes(sent.Get("persistent_storages"), preview)
		}
	}
}
