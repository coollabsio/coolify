package projectconfig

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/export"
	"app/internal/phpvalue"
	"app/internal/secretmanager"
)

// canonical is the canonical() of the adapter: a resource of the file in the form that export reads from the
// database. current is the stored resource, or nil.
func canonical(d Desired, current *export.Stored) *apiwrite.Map {
	kind := d.kind()
	out := clone(d.Entry)
	if out.Get("name") == nil {
		out.Set("name", d.Key)
	}
	switch kind {
	case "application":
		if out.Get("domains") != nil {
			setDomains(out)
		}
		if list := out.Get("ip_allowlist"); list != nil {
			out.Set("ip_allowlist", phpvalue.OrNil(strings.Join(compose.AllowlistEntries(apiwrite.String(list)), ",")))
		}
	case "service":
		if template := out.Get("template"); template != nil && export.PredefinedNetwork(apiwrite.String(template)) &&
			(out.Get("connect_to_docker_network") == nil || out.Get("connect_to_docker_network") == true) {
			out.Delete("connect_to_docker_network")
		}
	default:
		withStoredImage(out, current)
	}
	for _, f := range export.Fields(kind) {
		value, found := find(out, f.Path)
		if !found {
			continue
		}
		if value = castTo(f.Type, value); isDefault(f, value) {
			forget(out, f.Path)
		} else {
			out.SetPath(f.Path, value)
		}
	}
	if kind == "service" {
		canonicalServices(out)
	}
	for _, child := range children(kind) {
		value := child.canonical(out.Get(child.key))
		out.Delete(child.key)
		if value != nil {
			out.Set(child.key, value)
		}
	}
	sortGroups(out, kind)
	return out
}

func withStoredImage(entry *apiwrite.Map, current *export.Stored) {
	if current != nil && entry.Get("image") == nil {
		entry.Set("image", current.Image())
	}
}

func setDomains(entry *apiwrite.Map) {
	domains := domainsOf(entry.Get("domains"))
	if len(domains) == 0 {
		entry.Delete("domains")
		return
	}
	entry.Set("domains", phpvalue.AnyList(domains))
}

func domainsOf(value any) []string {
	domains := texts(cast(value))
	for i := range domains {
		domains[i] = export.NormalizeDomain(domains[i])
	}
	return domains
}

// clone copies the objects, so that a change does not reach the file.
func clone(value *apiwrite.Map) *apiwrite.Map {
	m := apiwrite.M()
	for _, key := range value.Keys() {
		item := value.Get(key)
		if child, ok := item.(*apiwrite.Map); ok {
			item = clone(child)
		}
		m.Set(key, item)
	}
	return m
}

// castTo is FieldValues::cast().
func castTo(kind string, value any) any {
	if value == nil {
		return nil
	}
	switch kind {
	case "boolean":
		return truthy(value)
	case "integer":
		if isNumeric(value) {
			return apiwrite.Int(value)
		}
	case "number":
		return toFloat(value)
	case "string":
		if !isArray(value) {
			return apiwrite.String(value)
		}
	}
	return value
}

func truthy(value any) bool {
	if isArray(value) {
		return !isEmpty(value)
	}
	return apiwrite.Bool(value)
}

func isNumeric(value any) bool {
	switch v := value.(type) {
	case int64, float64:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.Trim(v, " \t\n\r\v\f"), 64)
		return err == nil && !strings.ContainsAny(v, "xXnN_")
	}
	return false
}

func toFloat(value any) float64 {
	switch v := value.(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	}
	f, _ := strconv.ParseFloat(apiwrite.String(value), 64)
	return f
}

func isNothing(value any) bool { return value == nil || value == "" || isEmpty(value) }

func isDefault(f export.Field, value any) bool {
	if f.Column == "sticky_session_cookie_name" && export.GeneratedCookieName(apiwrite.String(value)) {
		return true
	}
	if isNothing(value) {
		return isNothing(f.Default)
	}
	return same(f.Default, value)
}

// forget removes a path and the groups that are empty after that.
func forget(value *apiwrite.Map, path string) {
	parts := strings.Split(path, ".")
	parent := value
	for _, part := range parts[:len(parts)-1] {
		parent = parent.Child(part)
	}
	parent.Delete(parts[len(parts)-1])
	if len(parts) > 1 && parent.Len() == 0 {
		forget(value, strings.Join(parts[:len(parts)-1], "."))
	}
}

func canonicalServices(out *apiwrite.Map) {
	services := apiwrite.M()
	for _, e := range cast(out.Get("services")) {
		if entry := canonicalPart(asMap(e.value)); entry.Len() > 0 {
			services.Set(e.key, entry)
		}
	}
	out.Delete("services")
	if services.Len() > 0 {
		out.Set("services", services.Sort())
	}
}

func partFields() []export.Field {
	applications, databases := export.ServiceFields()
	for _, f := range databases {
		if !slices.ContainsFunc(applications, func(known export.Field) bool { return known.Path == f.Path }) {
			applications = append(applications, f)
		}
	}
	return applications
}

func canonicalPart(entry *apiwrite.Map) *apiwrite.Map {
	if entry.Get("domains") != nil {
		setDomains(entry)
	}
	for _, f := range partFields() {
		if !entry.Has(f.Path) {
			continue
		}
		value := castTo(f.Type, entry.Get(f.Path))
		if value == nil || isEmpty(value) || same(value, f.Default) {
			entry.Delete(f.Path)
		} else {
			entry.Set(f.Path, value)
		}
	}
	return entry.Sort()
}

var sortedGroups = map[string][]string{
	"application": {"source", "build", "image", "ports", "network", "health_check", "limits", "deployment", "preview", "swarm", "basic_auth", "restart", "maintenance", "settings", "compose"},
	"database":    {"credentials", "config", "public", "ports", "limits", "health_check", "settings", "ssl"},
}

func sortGroups(value *apiwrite.Map, kind string) {
	switch kind {
	case "service":
		value.Sort()
	case "application":
		sortApplication(value)
	default:
		value.Sort()
		for _, group := range sortedGroups["database"] {
			if child := value.Child(group); child != nil {
				child.Sort()
			}
		}
	}
}

func sortApplication(value *apiwrite.Map) {
	if isList(value) {
		return
	}
	if get(value, "build", "pack") == "dockerfile" && get(value, "build", "dockerfile_location") == "/Dockerfile" {
		value.Child("build").Delete("dockerfile_location")
	}
	value.Sort()
	for _, group := range sortedGroups["application"] {
		if child := value.Child(group); child != nil {
			sortApplication(child)
		}
	}
}

// child is one ChildRecords class. canonical gives nil when the file has no records.
type child struct {
	key       string
	canonical func(any) any
}

var allChildren = []child{
	{"env", each(canonicalVariable, false)},
	{"storages", each(canonicalStorage, true)},
	{"files", each(func(e *apiwrite.Map) *apiwrite.Map {
		return withoutDefaults(e, map[string]any{"is_directory": false, "is_host_file": false, "preview_suffix": true})
	}, true)},
	{"scheduled_tasks", each(func(e *apiwrite.Map) *apiwrite.Map {
		return withoutDefaults(e, map[string]any{"enabled": true, "timeout": int64(300), "use_shell": true})
	}, true)},
	{"backups", canonicalBackups},
	{"tags", canonicalTags},
	{"secret_manager", canonicalSources},
	{"additional_servers", canonicalServers},
	{"storage_backups", each(canonicalVolumeBackup, true)},
}

func children(kind string) []child {
	skipped := []string{"scheduled_tasks", "additional_servers"}
	switch kind {
	case "application":
		skipped = []string{"backups"}
	case "service":
		skipped = []string{"storages", "files", "backups", "additional_servers"}
	}
	return slices.DeleteFunc(slices.Clone(allChildren), func(c child) bool { return slices.Contains(skipped, c.key) })
}

func each(change func(*apiwrite.Map) *apiwrite.Map, sorted bool) func(any) any {
	return func(value any) any {
		if !isArray(value) || isEmpty(value) {
			return nil
		}
		result := apiwrite.M()
		for _, e := range entries(value) {
			result.Set(e.key, change(asMap(e.value)))
		}
		if sorted {
			result.Sort()
		}
		return result
	}
}

func canonicalVariable(entry *apiwrite.Map) *apiwrite.Map {
	preview := entry.Get("preview")
	canonicalValue(entry)
	if preview != nil {
		if own := canonicalValue(asMap(preview)); !same(own, entry) {
			entry.Set("preview", own)
		}
	}
	return entry
}

var (
	flagDefaults    = map[string]bool{"buildtime": true, "runtime": true, "literal": false, "multiline": false}
	generatedLength = map[string]int64{"password": 64, "base64": 32}
)

func canonicalValue(entry *apiwrite.Map) *apiwrite.Map {
	entry.Delete("preview")
	for flag, standard := range flagDefaults {
		if entry.Get(flag) == standard {
			entry.Delete(flag)
		}
	}
	if containers := entry.Get("containers"); containers != nil {
		names := sortTexts(unique(texts(entries(containers))))
		entry.Set("containers", phpvalue.AnyList(names))
		if len(names) == 0 {
			entry.Delete("containers")
		}
	}
	if kind := entry.Get("generate"); kind != nil {
		if rotation := entry.Get("rotation"); rotation == nil || rotation == int64(0) {
			entry.Delete("rotation")
		}
		if length, ok := entry.Get("length").(int64); ok && length == generatedLength[apiwrite.String(kind)] {
			entry.Delete("length")
		}
	}
	return entry.Sort()
}

func canonicalStorage(entry *apiwrite.Map) *apiwrite.Map {
	for key, standard := range map[string]any{"preview_suffix": true, "external": false, "host_path": nil} {
		if value := entry.Get(key); value == nil || value == standard {
			entry.Delete(key)
		}
	}
	return entry.Sort()
}

func withoutDefaults(entry *apiwrite.Map, defaults map[string]any) *apiwrite.Map {
	for _, key := range entry.Keys() {
		value := entry.Get(key)
		standard, known := defaults[key]
		if value == nil || value == "" || known && same(standard, value) {
			entry.Delete(key)
		}
	}
	return entry.Sort()
}

type option struct {
	key, column string
	standard    any
	kind        string
}

// databaseBackup and volumeBackup are the FIELDS of ScheduledBackups and StorageBackups.
var databaseBackup = []option{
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
	{"retention_local_max_storage", "database_backup_retention_max_storage_locally", "0", "string"},
	{"retention_s3_amount", "database_backup_retention_amount_s3", int64(0), "integer"},
	{"retention_s3_days", "database_backup_retention_days_s3", int64(0), "integer"},
	{"retention_s3_max_storage", "database_backup_retention_max_storage_s3", "0", "string"},
	{"missing_backup_notification_days", "missing_backup_notification_days", "0", "string"},
}

var volumeBackup = []option{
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

func canonicalOptions(entry *apiwrite.Map, options []option, keepsNull bool) {
	for _, o := range options {
		if !entry.Has(o.key) {
			continue
		}
		value := entry.Get(o.key)
		switch {
		case value == nil && (keepsNull || o.kind == "string"):
		case o.kind == "integer":
			value = apiwrite.Int(value)
		case o.kind == "boolean":
			value = truthy(value)
		default:
			value = castTo(o.kind, value)
		}
		if value == nil || value == "" || value == o.standard {
			entry.Delete(o.key)
		} else {
			entry.Set(o.key, value)
		}
	}
}

func canonicalBackups(value any) any {
	if !isArray(value) || isEmpty(value) {
		return nil
	}
	list := []any{}
	for _, e := range entries(value) {
		entry := asMap(e.value)
		canonicalOptions(entry, databaseBackup, false)
		if entry.Get("s3_storage") == nil {
			entry.Delete("s3_storage")
		}
		list = append(list, entry.Sort())
	}
	return list
}

func canonicalVolumeBackup(entry *apiwrite.Map) *apiwrite.Map {
	canonicalOptions(entry, volumeBackup, true)
	storages := unique(texts(cast(entry.Get("s3_storage"))))
	switch len(storages) {
	case 0:
		entry.Delete("s3_storage")
	case 1:
		entry.Set("s3_storage", storages[0])
	default:
		sortTexts(storages[1:])
		entry.Set("s3_storage", phpvalue.AnyList(storages))
	}
	return entry.Sort()
}

func canonicalTags(value any) any {
	if !isArray(value) || isEmpty(value) {
		return nil
	}
	return phpvalue.AnyList(sortTexts(unique(texts(entries(value)))))
}

type source struct {
	name, token string
	settings    []entry
}

// sourcesOf reads both forms of "secret_manager". Entries without a token are left out.
func sourcesOf(value any) []source {
	list := entries(value)
	if !isList(value) {
		// The name is always the default source.
		only := asMap(value)
		only.Set("name", secretmanager.Default)
		list = []entry{{"0", only}}
	}
	var sources []source
	for _, e := range list {
		if get(e.value, "token") == nil {
			continue
		}
		next := source{apiwrite.String(get(e.value, "name")), apiwrite.String(get(e.value, "token")), cast(get(e.value, "settings"))}
		if i := slices.IndexFunc(sources, func(s source) bool { return s.name == next.name }); i >= 0 {
			sources[i] = next
		} else {
			sources = append(sources, next)
		}
	}
	return sources
}

func canonicalSources(value any) any {
	sources := sourcesOf(value)
	if len(sources) == 0 {
		return nil
	}
	slices.SortStableFunc(sources, func(a, b source) int { return cmp.Compare(a.name, b.name) })
	list := []any{}
	for _, s := range sources {
		settings := apiwrite.M()
		for _, e := range s.settings {
			if apiwrite.Filled(e.value) {
				settings.Set(e.key, e.value)
			}
		}
		entry := apiwrite.M("name", s.name, "token", s.token)
		if settings.Len() > 0 {
			entry.Set("settings", settings.Sort())
		}
		list = append(list, entry)
	}
	if first := list[0].(*apiwrite.Map); len(list) == 1 && sources[0].name == secretmanager.Default {
		first.Delete("name")
		return first
	}
	return list
}

func canonicalServers(value any) any {
	if !isArray(value) || isEmpty(value) {
		return nil
	}
	list := []any{}
	for _, e := range entries(value) {
		entry := apiwrite.M("server", e.value)
		if isArray(e.value) {
			entry = asMap(e.value).Sort()
		}
		list = append(list, entry)
	}
	slices.SortStableFunc(list, func(a, b any) int {
		return cmp.Or(compareText(get(a, "server"), get(b, "server")), compareText(get(a, "destination"), get(b, "destination")))
	})
	return list
}
