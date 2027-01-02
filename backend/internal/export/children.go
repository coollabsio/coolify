package export

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

func (x Exporter) children(r resource, result *phpvalue.Map) error {
	model := `App\Models\` + r.kind.Model
	database := r.kind.name != "application" && r.kind.name != "service"
	add := func(key string, read func() (any, error)) error {
		value, err := read()
		if err == nil && filled(value) {
			result.Set(key, value)
		}
		return err
	}
	readers := []struct {
		key     string
		skip    bool
		execute func() (any, error)
	}{
		{"env", false, func() (any, error) { return x.variables(r, model) }},
		{"storages", r.kind.name == "service" || text(r.row, "build_pack") == "dockercompose", func() (any, error) { return x.storages(r, model, false) }},
		{"files", r.kind.name == "service" || text(r.row, "build_pack") == "dockercompose", func() (any, error) { return x.files(r, model) }},
		{"scheduled_tasks", database, func() (any, error) { return x.tasks(r) }},
		{"backups", !database, func() (any, error) { return x.backups(r, model) }},
		{"tags", false, func() (any, error) { return x.tags(r, model) }},
		{"secret_manager", false, func() (any, error) { return x.secretManager(r, model) }},
		{"additional_servers", r.kind.name != "application", func() (any, error) { return x.additionalServers(r) }},
		{"storage_backups", false, func() (any, error) { return x.storageBackups(r, model) }},
	}
	for _, reader := range readers {
		if reader.skip {
			continue
		}
		if err := add(reader.key, reader.execute); err != nil {
			return err
		}
	}
	return nil
}

// withoutDefaults drops empty values and defaults, and sorts the rest.
func withoutDefaults(entry *phpvalue.Map, defaults map[string]any) *phpvalue.Map {
	for _, key := range entry.Keys() {
		value := entry.Get(key)
		if value == nil || value == "" || phpvalue.SameScalar(defaults[key], value) {
			entry.Delete(key)
		}
	}
	return entry.Sort()
}

var (
	sharedReference = regexp.MustCompile(`^\{\{[\s\v]*((?:team|project|environment|server|vault)\.[A-Za-z_][A-Za-z0-9_]*|vault\.[a-z0-9][a-z0-9_-]{0,62}\.[A-Za-z_][A-Za-z0-9_]*)[\s\v]*\}\}$`)
	composeVariable = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)
	envFlags        = []struct {
		key, column string
		standard    bool
	}{{"buildtime", "is_buildtime", true}, {"runtime", "is_runtime", true}, {"literal", "is_literal", false}, {"multiline", "is_multiline", false}}
	generatedLength = map[string]int64{"password": 64, "base64": 32}
)

func (x Exporter) variables(r resource, model string) (any, error) {
	rows, err := x.rows(`SELECT row_to_json(v) FROM environment_variables v
 WHERE resourceable_type=$1 AND resourceable_id=$2 ORDER BY "order",id`, model, r.id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	generated, err := x.generatedVariables(r)
	if err != nil {
		return nil, err
	}
	production, preview := phpvalue.New(), phpvalue.New()
	for _, row := range rows {
		key := text(row, "key")
		meta, _ := row.Get("config_meta").(*phpvalue.Map)
		if generated(key) && meta.Len() == 0 {
			continue
		}
		isPreview := row.Get("is_preview") == true
		// A preview that follows production has no entry of its own.
		if isPreview && truthy(meta.Get("follows")) {
			continue
		}
		entry, err := x.variable(row, meta)
		if err != nil {
			return nil, err
		}
		if isPreview {
			preview.Set(key, entry)
		} else {
			production.Set(key, entry)
		}
	}
	for _, key := range production.Keys() {
		if own := preview.Child(key); own != nil && !sameJSON(own, production.Child(key)) {
			production.Child(key).Set("preview", own)
		}
	}
	return production, nil
}

func sameJSON(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func (x Exporter) variable(row, meta *phpvalue.Map) (*phpvalue.Map, error) {
	entry := phpvalue.New()
	form := text(meta, "form")
	var value string
	if form == "value" || form != "required" && form != "generate" && form != "ref" {
		if raw := text(row, "value"); raw != "" {
			plain, err := cryptreader.SerializedString(x.Crypt, raw)
			if err != nil {
				return nil, err
			}
			value = plain
			if trimmed := strings.Trim(plain, "\r\n"); !strings.Contains(trimmed, "\n") {
				value = trimmed
			}
		}
	}
	switch form {
	case "value":
		entry.Set("value", value)
	case "required":
		entry.Set("required", true)
	case "generate":
		kind := "password"
		if meta.Get("generate") != nil {
			kind = text(meta, "generate")
		}
		entry.Set("generate", kind)
		for _, key := range []string{"length", "rotation"} {
			if option := meta.Get(key); truthy(option) && (key != "length" || toInt(option) != generatedLength[kind]) {
				entry.Set(key, option)
			}
		}
	case "ref":
		entry.Set("ref", meta.Get("ref"))
	default:
		if match := sharedReference.FindStringSubmatch(value); match != nil {
			entry.Set("ref", match[1])
		} else {
			entry.Set("required", true)
		}
	}
	for _, flag := range envFlags {
		if on := truthy(row.Get(flag.column)); on != flag.standard {
			entry.Set(flag.key, on)
		}
	}
	if containers, ok := row.Get("compose_services").([]any); ok && len(containers) > 0 {
		entry.Set("containers", sortedTexts(containers))
	}
	return entry.Sort(), nil
}

func sortedTexts(values []any) []any {
	texts := make([]string, len(values))
	for i, value := range values {
		texts[i] = toText(value)
	}
	slices.SortStableFunc(texts, phpvalue.Compare)
	texts = slices.Compact(texts)
	sorted := make([]any, len(texts))
	for i, value := range texts {
		sorted[i] = value
	}
	return sorted
}

// generatedVariables tells which variables Coolify creates itself. The file leaves them out.
func (x Exporter) generatedVariables(r resource) (func(string) bool, error) {
	if r.kind.name != "service" && text(r.row, "build_pack") != "dockercompose" {
		return func(key string) bool { return slices.Contains(r.kind.keys, key) }, nil
	}
	keys := map[string]bool{}
	for _, match := range composeVariable.FindAllStringSubmatch(text(r.row, "docker_compose_raw"), -1) {
		keys[match[1]] = true
	}
	if template := text(r.row, "service_type"); r.kind.name == "service" && phpvalue.Filled(template) {
		raw, err := os.ReadFile(filepath.Join(x.Root, "templates", "service-templates-latest.json"))
		if err != nil {
			return nil, err
		}
		var templates map[string]struct{ Envs string }
		if err := json.Unmarshal(raw, &templates); err != nil {
			return nil, err
		}
		envs, err := base64.StdEncoding.DecodeString(templates[template].Envs)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.FieldsFunc(string(envs), func(c rune) bool { return c == '\n' || c == '\r' }) {
			key, _, _ := strings.Cut(line, "=")
			keys[key] = true
		}
	}
	return func(key string) bool { return strings.HasPrefix(key, "SERVICE_") || keys[key] }, nil
}

func volumeKey(uuid, name string) string {
	for _, part := range []string{uuid + "-", "-" + uuid, uuid + "_", "_" + uuid} {
		if strings.Contains(name, part) {
			return strings.ReplaceAll(name, part, "")
		}
	}
	return name
}

const persistentVolumes = `SELECT row_to_json(v) FROM local_persistent_volumes v WHERE resource_type=$1 AND resource_id=$2 ORDER BY id`

func (x Exporter) storages(r resource, model string, includeDefaults bool) (*phpvalue.Map, error) {
	rows, err := x.rows(persistentVolumes, model, r.id)
	if err != nil {
		return nil, err
	}
	result := phpvalue.New()
	for _, row := range rows {
		name := text(row, "name")
		key := volumeKey(r.uuid, name)
		entry := phpvalue.New("mount", row.Get("mount_path"))
		if filled(row.Get("host_path")) {
			entry.Set("host_path", row.Get("host_path"))
		}
		if !truthy(row.Get("is_preview_suffix_enabled")) {
			entry.Set("preview_suffix", false)
		}
		if truthy(row.Get("is_external")) {
			entry.Set("external", true)
		}
		if key == name {
			entry.Set("volume_name", name)
		}
		if !includeDefaults && entry.Len() == 1 && slices.Contains(r.kind.volumes, key) && entry.Get("mount") == apiwrite.DatabaseMount(string("standalone_"+r.kind.name), key, text(r.row, "image")) {
			continue
		}
		result.Set(key, entry.Sort())
	}
	return result.Sort(), nil
}

func (x Exporter) files(r resource, model string) (any, error) {
	rows, err := x.rows(`SELECT row_to_json(f) FROM local_file_volumes f
 WHERE resource_type=$1 AND resource_id=$2 AND NOT is_based_on_git ORDER BY id`, model, r.id)
	if err != nil {
		return nil, err
	}
	result := phpvalue.New()
	for _, row := range rows {
		directory := truthy(row.Get("is_directory"))
		var content any
		if raw, ok := row.Get("content").(string); ok && !directory {
			if content, err = cryptreader.String(x.Crypt, raw); err != nil {
				return nil, err
			}
		}
		result.Set(text(row, "mount_path"), withoutDefaults(phpvalue.New(
			"content", content, "is_directory", directory, "is_host_file", truthy(row.Get("is_host_file")),
			"chown", row.Get("chown"), "chmod", row.Get("chmod"), "preview_suffix", truthy(row.Get("is_preview_suffix_enabled")),
		), map[string]any{"is_directory": false, "is_host_file": false, "preview_suffix": true}))
	}
	return result.Sort(), nil
}

func (x Exporter) tasks(r resource) (any, error) {
	rows, err := x.rows(`SELECT row_to_json(t) FROM scheduled_tasks t WHERE `+r.kind.name+`_id=$1 ORDER BY id`, r.id)
	if err != nil {
		return nil, err
	}
	result := phpvalue.New()
	for _, row := range rows {
		result.Set(text(row, "name"), withoutDefaults(phpvalue.New(
			"command", row.Get("command"), "frequency", row.Get("frequency"), "container", row.Get("container"),
			"timeout", toInt(row.Get("timeout")), "enabled", truthy(row.Get("enabled")), "use_shell", truthy(row.Get("use_shell")),
		), map[string]any{"enabled": true, "timeout": int64(300), "use_shell": true}))
	}
	return result.Sort(), nil
}

func (x Exporter) tags(r resource, model string) (any, error) {
	rows, err := x.rows(`SELECT row_to_json(t) FROM taggables g JOIN tags t ON t.id=g.tag_id WHERE g.taggable_type=$1 AND g.taggable_id=$2`, model, r.id)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = text(row, "name")
	}
	slices.SortStableFunc(names, phpvalue.Compare)
	tags := make([]any, len(names))
	for i, name := range names {
		tags[i] = name
	}
	return tags, nil
}

func (x Exporter) secretManager(r resource, model string) (any, error) {
	rows, err := x.rows(`SELECT json_build_object('name',l.name,'token',t.name,'settings',l.settings)
 FROM secret_manager_links l JOIN integration_tokens t ON t.id=l.integration_token_id
 WHERE l.resourceable_type=$1 AND l.resourceable_id=$2 ORDER BY l.name COLLATE "C"`, model, r.id)
	if err != nil {
		return nil, err
	}
	sources := []any{}
	for _, row := range rows {
		entry := phpvalue.New("name", row.Get("name"), "token", row.Get("token"))
		if settings := row.Child("settings"); settings != nil {
			for _, key := range settings.Keys() {
				if !filled(settings.Get(key)) {
					settings.Delete(key)
				}
			}
			if settings.Len() > 0 {
				entry.Set("settings", settings.Sort())
			}
		}
		sources = append(sources, entry)
	}
	if len(sources) == 1 && sources[0].(*phpvalue.Map).Get("name") == "default" {
		sources[0].(*phpvalue.Map).Delete("name")
		return sources[0], nil
	}
	return sources, nil
}

func (x Exporter) additionalServers(r resource) (any, error) {
	rows, err := x.Tx.QueryContext(x.Ctx, `SELECT s.name,CASE WHEN `+destinationCount("s.id")+`>1 THEN d.network END
 FROM additional_destinations a JOIN standalone_dockers d ON d.id=a.standalone_docker_id
 JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL WHERE a.application_id=$1`, r.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var servers [][2]string
	for rows.Next() {
		var name string
		var network sql.NullString
		if err := rows.Scan(&name, &network); err != nil {
			return nil, err
		}
		servers = append(servers, [2]string{name, network.String})
	}
	slices.SortStableFunc(servers, func(a, b [2]string) int {
		if order := phpvalue.Compare(a[0], b[0]); order != 0 {
			return order
		}
		return phpvalue.Compare(a[1], b[1])
	})
	entries := []any{}
	for _, server := range servers {
		entry := phpvalue.New()
		if server[1] != "" {
			entry.Set("destination", server[1])
		}
		entry.Set("server", server[0])
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

type backupField struct {
	key, column string
	standard    any
	kind        string
}

var databaseBackup = []backupField{
	{"frequency", "frequency", nil, "string"},
	{"enabled", "enabled", true, "boolean"},
	{"description", "description", nil, "string"},
	{"save_s3", "save_s3", true, "boolean"},
	{"databases", "databases_to_backup", nil, "string"},
	{"dump_all", "dump_all", false, "boolean"},
	{"timeout", "timeout", int64(3600), "integer"},
	{"disable_local_backup", "disable_local_backup", false, "boolean"},
	{"retention_local_amount", "database_backup_retention_amount_locally", int64(0), "integer"},
	{"retention_local_days", "database_backup_retention_days_locally", int64(0), "integer"},
	{"retention_local_max_storage", "database_backup_retention_max_storage_locally", "0", "float"},
	{"retention_s3_amount", "database_backup_retention_amount_s3", int64(0), "integer"},
	{"retention_s3_days", "database_backup_retention_days_s3", int64(0), "integer"},
	{"retention_s3_max_storage", "database_backup_retention_max_storage_s3", "0", "float"},
	{"missing_backup_notification_days", "missing_backup_notification_days", "0", "string"},
}

var volumeBackup = []backupField{
	{"frequency", "frequency", nil, "string"},
	{"enabled", "enabled", true, "boolean"},
	{"save_s3", "save_s3", false, "boolean"},
	{"disable_local_backup", "disable_local_backup", false, "boolean"},
	{"stop_during_backup", "stop_during_backup", false, "boolean"},
	{"retention_local_amount", "retention_amount_locally", int64(7), "integer"},
	{"retention_local_days", "retention_days_locally", int64(0), "integer"},
	{"retention_local_max_storage", "retention_max_storage_locally", 0.0, "number"},
	{"retention_s3_amount", "retention_amount_s3", int64(7), "integer"},
	{"retention_s3_days", "retention_days_s3", int64(0), "integer"},
	{"retention_s3_max_storage", "retention_max_storage_s3", 0.0, "number"},
	{"timeout", "timeout", int64(36000), "integer"},
	{"missing_backup_notification_days", "missing_backup_notification_days", int64(0), "integer"},
}

func backupEntry(row *phpvalue.Map, fields []backupField) *phpvalue.Map {
	entry := phpvalue.New()
	for _, f := range fields {
		value := row.Get(f.column)
		if value == nil && f.kind != "boolean" && f.kind != "integer" {
			continue
		}
		switch f.kind {
		case "float":
			value = toText(toFloat(value))
		case "integer":
			value = toInt(value)
		default:
			value = cast(f.kind, value)
		}
		if value != "" && value != nil && value != f.standard {
			entry.Set(f.key, value)
		}
	}
	return entry
}

func (x Exporter) backups(r resource, model string) (any, error) {
	rows, err := x.rows(`SELECT row_to_json(x) FROM (SELECT b.*,s.name AS s3_name FROM scheduled_database_backups b
 LEFT JOIN s3_storages s ON s.id=b.s3_storage_id WHERE b.database_type=$1 AND b.database_id=$2 ORDER BY b.id) x`, model, r.id)
	if err != nil {
		return nil, err
	}
	entries := []any{}
	for _, row := range rows {
		entry := backupEntry(row, databaseBackup)
		if storage := row.Get("s3_name"); storage != nil {
			entry.Set("s3_storage", storage)
		}
		entries = append(entries, entry.Sort())
	}
	return entries, nil
}

func (x Exporter) storageBackups(r resource, model string) (any, error) {
	owners := sqltext.SQL(`SELECT $1::text AS model,$2::bigint AS id,0 AS position`)
	if r.kind.name == "service" {
		owners = `SELECT 'App\Models\ServiceApplication' AS model,id,0 AS position FROM service_applications WHERE $1<>'' AND service_id=$2 AND deleted_at IS NULL
 UNION ALL SELECT 'App\Models\ServiceDatabase',id,1 FROM service_databases WHERE service_id=$2 AND deleted_at IS NULL`
	}
	// Volumes with the same key share one entry. The oldest volume that has a schedule gives it.
	rows, err := x.rows(`SELECT row_to_json(x) FROM (
 SELECT v.name AS volume,b.*,
 (SELECT json_agg(s.name ORDER BY s.id=b.s3_storage_id DESC NULLS LAST,s.name) FROM scheduled_volume_backup_s3_storage m
 JOIN s3_storages s ON s.id=m.s3_storage_id WHERE m.scheduled_volume_backup_id=b.id) AS selected,
 (SELECT s.name FROM s3_storages s WHERE s.id=b.s3_storage_id) AS s3_name
 FROM (`+owners+`) o JOIN local_persistent_volumes v ON v.resource_type=o.model AND v.resource_id=o.id
 JOIN LATERAL (SELECT * FROM scheduled_volume_backups WHERE backupable_type='App\Models\LocalPersistentVolume' AND backupable_id=v.id ORDER BY id LIMIT 1) b ON true
 ORDER BY v.id) x`, model, r.id)
	if err != nil {
		return nil, err
	}
	result := phpvalue.New()
	for _, row := range rows {
		key := volumeKey(r.uuid, text(row, "volume"))
		if result.Has(key) {
			continue
		}
		entry := backupEntry(row, volumeBackup)
		storages, _ := row.Get("selected").([]any)
		if len(storages) == 0 && row.Get("s3_name") != nil {
			storages = []any{row.Get("s3_name")}
		}
		if len(storages) > 0 {
			first := storages[0]
			others := slices.DeleteFunc(sortedTexts(storages[1:]), func(name any) bool { return name == first })
			if len(others) == 0 {
				entry.Set("s3_storage", first)
			} else {
				entry.Set("s3_storage", append([]any{first}, others...))
			}
		}
		result.Set(key, entry.Sort())
	}
	return result.Sort(), nil
}
