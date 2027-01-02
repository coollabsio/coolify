package servertransfer

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/databases"
	"app/internal/dbstart/certs"
	"app/internal/dockerconf"
	"app/internal/logdrain"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/servers"
	"app/internal/storageprobe"
)

// The IDs of a bundle go into file paths and local shell commands, so ServerTransferBundle::ID_PATTERN limits them.
var bundleID = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}\z`)

// maxItems is ServerTransferBundle::MAX_ITEMS: the most items of each list, summed over the bundle.
var maxItems = map[string]int{
	"projects": 1000, "environments": 5000, "applications": 5000, "databases": 5000, "services": 2000, "previews": 10000,
	"environment_variables": 50000, "environment_variables_preview": 50000, "shared_environment_variables": 20000,
	"persistent_storages": 20000, "file_storages": 20000, "scheduled_tasks": 10000, "scheduled_backups": 10000, "volume_backups": 10000,
	"tags": 20000, "resource_links": 10000, "destinations": 1000, "private_keys": 1000, "github_apps": 1000, "gitlab_apps": 1000,
	"gitea_apps": 1000, "s3_storages": 1000, "cloud_provider_tokens": 1000, "integration_tokens": 1000, "dns_zones": 1000,
	"managed_dns_records": 10000, "ssl_certificates": 10000, "image_scan_policies": 10000, "image_scan_ignores": 20000,
	"warnings": 1000, "post_transfer_checklist": 1000,
}

// item is one element of a PHP array that is an array itself.
type item struct {
	key string
	*apiwrite.Map
}

// asMap is a PHP array with its keys as text.
func asMap(value any) *apiwrite.Map {
	switch v := value.(type) {
	case *apiwrite.Map:
		if v != nil {
			return v
		}
	case []any:
		m := apiwrite.M()
		for i, element := range v {
			m.Set(strconv.Itoa(i), element)
		}
		return m
	}
	return apiwrite.M()
}

// items are the elements of a list that are arrays themselves.
func items(value any) []item {
	list, out := asMap(value), []item{}
	for _, key := range list.Keys() {
		if element := list.Get(key); phpvalue.IsArray(element) {
			out = append(out, item{key, asMap(element)})
		}
	}
	return out
}

// isSequential is array_is_list().
func isSequential(value any) bool {
	for i, key := range asMap(value).Keys() {
		if key != strconv.Itoa(i) {
			return false
		}
	}
	return true
}

type validator struct {
	u       *apiwrite.Unit
	safeURL func(outbound.Rule) apiwrite.RuleFunc
	errors  []string
}

// validate is ServerTransferBundle::validate().
func validate(u *apiwrite.Unit, safeURL func(outbound.Rule) apiwrite.RuleFunc, version string, bundle *apiwrite.Map) (errs, warnings []string) {
	v := &validator{u: u, safeURL: safeURL}
	add := func(message string) { v.errors = append(v.errors, message) }
	if schema := bundle.Get("schema_version"); schema == nil {
		add("Missing schema_version.")
	} else if !supportsSchemaVersion(apiwrite.Int(schema)) {
		add(fmt.Sprintf("Unsupported schema_version %s. Expected %d to %d.", apiwrite.String(schema), oldestSchemaVersion, SchemaVersion))
	}
	if source, _ := bundle.Get("coolify_version").(string); source == "" {
		add("Missing coolify_version. Export the server again with Coolify " + version + " or newer.")
	} else if phpvalue.CompareVersions(source, version) > 0 {
		add(fmt.Sprintf("This bundle was exported from Coolify %s. Upgrade this instance (Coolify %s) to %[1]s or newer before you import it.", source, version))
	}
	if export, _ := bundle.Get("export_id").(string); export == "" {
		add("Missing export_id.")
	}
	if server := bundle.Get("server"); !phpvalue.IsArray(server) {
		add("Missing server payload.")
	} else {
		for _, field := range []string{"uuid", "name", "ip", "port", "user"} {
			if !asMap(server).Has(field) {
				add("Missing server." + field + ".")
			}
		}
	}
	if key := bundle.Get("private_key"); !phpvalue.IsArray(key) {
		add("Missing private_key payload.")
	} else if apiwrite.Blank(phpvalue.At(key, "private_key")) {
		add("Missing private_key.private_key material.")
	}
	if destinations := bundle.Get("destinations"); !phpvalue.IsArray(destinations) {
		add("Missing destinations array.")
	} else if asMap(destinations).Len() == 0 {
		warnings = append(warnings, "Bundle has no destinations; a default destination will be used.")
	}
	if !phpvalue.IsArray(bundle.Get("projects")) {
		add("Missing projects array.")
	}
	v.content(bundle)
	return v.errors, warnings
}

// content is ServerTransferBundle::contentErrors(): each value gets the validation of the normal API.
func (v *validator) content(bundle *apiwrite.Map) {
	before := len(v.errors)
	counts := apiwrite.M()
	v.walk(bundle, "", counts)
	for _, key := range counts.Keys() {
		if count := counts.Get(key).(int); count > maxItems[key] {
			v.errors = append(v.errors, fmt.Sprintf("The bundle has %d %s. A bundle can have at most %d %[2]s.", count, key, maxItems[key]))
		}
	}
	// A bundle with a bad ID or too many items stops here.
	if len(v.errors) > before {
		return
	}
	v.server(bundle)
	for _, destination := range items(bundle.Get("destinations")) {
		v.check("destinations."+destination.key+".network", destination.Get("network"), "nullable", "string", "max:255", pattern("DOCKER_NETWORK_PATTERN"))
	}
	v.gitSources(bundle)
	v.storages(bundle)
	v.certificates(bundle)
	for _, backup := range items(bundle.Get("volume_backups")) {
		v.cron("volume_backups."+backup.key+".frequency", backup.Get("frequency"))
	}
	for _, field := range []string{"docker_cleanup_frequency", "server_disk_usage_check_frequency", "patch_check_frequency"} {
		v.cron("server.settings."+field, phpvalue.At(bundle, "server", "settings", field))
	}
	for _, project := range items(bundle.Get("projects")) {
		for _, environment := range items(project.Get("environments")) {
			v.environment("projects."+project.key+".environments."+environment.key, environment)
		}
	}
}

// walk checks every ID and counts the items of the lists that have a limit.
func (v *validator) walk(node *apiwrite.Map, path string, counts *apiwrite.Map) {
	for _, key := range node.Keys() {
		value, where := node.Get(key), key
		if path != "" {
			where = path + "." + key
		}
		if key == "uuid" || strings.HasSuffix(key, "_uuid") {
			v.id(where, value)
		} else if strings.HasSuffix(key, "_uuids") {
			ids := asMap(value)
			if !phpvalue.IsArray(value) {
				ids = apiwrite.M("0", value)
			}
			for _, i := range ids.Keys() {
				v.id(where+"."+i, ids.Get(i))
			}
			continue
		}
		if !phpvalue.IsArray(value) {
			continue
		}
		list := asMap(value)
		if _, limited := maxItems[key]; limited {
			count := list.Len()
			if !isSequential(value) {
				count = 0
				for _, k := range list.Keys() {
					count += asMap(list.Get(k)).Len()
				}
			}
			total, _ := counts.Get(key).(int)
			counts.Set(key, total+count)
		}
		v.walk(list, where, counts)
	}
}

func (v *validator) id(where string, value any) {
	if value == nil || value == "" {
		return
	}
	if text, ok := value.(string); !ok || !bundleID.MatchString(text) {
		v.errors = append(v.errors, where+" is not a valid id. An id may only contain letters, digits, hyphens, and underscores (at most 64 characters).")
	}
}

// all is $errors->all().
func all(errs *apiwrite.Errors) (messages []string) {
	errs.All(func(_, message string) { messages = append(messages, message) })
	return messages
}

// check validates one value, with its path as the name in the messages.
func (v *validator) check(where string, value any, rules ...any) {
	errs := apiwrite.Input{Map: apiwrite.M("value", value)}.Validate(apiwrite.Messages{"attributes.value": where}, apiwrite.F("value", rules...))
	v.errors = append(v.errors, all(errs)...)
}

// pattern is a regex rule with a constant of ValidationPatterns.
func pattern(name string) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, _ string, value any) []string {
		if !phpvalue.IsArray(value) && apiwrite.PatternOf(name).Match(apiwrite.String(value)) {
			return nil
		}
		return []string{"The :attribute field format is invalid."}
	}
}

// stored gives the columns of a record the rules of the forms and the API. An older instance can have a value from before
// the rules, so the message says what to do.
func (v *validator) stored(where string, values *apiwrite.Map, rules ...apiwrite.FieldRules) {
	for _, rule := range rules {
		value := values.Get(rule.Name)
		if value == nil {
			continue
		}
		before := len(v.errors)
		v.check(where+"."+rule.Name, value, rule.Rules...)
		for i := before; i < len(v.errors); i++ {
			if v.errors[i] += changeOnSource; !strings.Contains(v.errors[i], where+"."+rule.Name) {
				v.errors[i] = where + "." + rule.Name + ": " + v.errors[i]
			}
		}
	}
}

const changeOnSource = " Change it on the source instance, then export the server again."

func (v *validator) server(bundle *apiwrite.Map) {
	settings := logdrain.ConvertLegacy(asMap(phpvalue.At(bundle, "server", "settings")))
	v.stored("server.settings", settings, serverRules...)
	for _, field := range logdrain.Fields {
		v.stored("server.settings.logdrain_config."+string(field.Type), asMap(phpvalue.At(settings, "logdrain_config", string(field.Type))), apiwrite.F(field.Key, field.Rules...))
	}
	if kind := phpvalue.At(bundle, "server", "proxy", "type"); !apiwrite.Blank(kind) && !servers.ValidProxyType(apiwrite.String(kind)) {
		v.errors = append(v.errors, "The server.proxy.type is invalid.")
	}
	// Coolify writes an MD5 hash here, and the proxy save puts it into shell commands.
	v.check("server.proxy.last_saved_settings", phpvalue.At(bundle, "server", "proxy", "last_saved_settings"), "nullable", "string", `regex:/\A[0-9a-f]{32}\z/`)
	// Line breaks would add blocks to the proxy configuration. Older servers can have any other text.
	v.check("server.proxy.redirect_url", phpvalue.At(bundle, "server", "proxy", "redirect_url"), "nullable", "string", `not_regex:/[\x00-\x1F\x7F]/`)
	v.check("server.detected_traefik_version", phpvalue.At(bundle, "server", "detected_traefik_version"), "nullable", "string", "max:255", `regex:/\A[A-Za-z0-9.+_-]+\z/`)
}

var resolverRule = apiwrite.F("traefik_certificate_resolver", "nullable|string|max:255", `regex:/^[A-Za-z0-9_-]+$/`)

var serverRules = []apiwrite.FieldRules{
	resolverRule,
	apiwrite.F("wildcard_domain", "nullable|url"),
	apiwrite.F("public_ipv4", "nullable|ipv4"),
	apiwrite.F("public_ipv6", "nullable|ipv6"),
	apiwrite.F("server_timezone", "string|timezone"),
	apiwrite.F("traffic_ip_mode", "string|in:full,anonymized,off"),
}

// applicationRules are the rules of the API, for the columns of applications and application_settings.
var applicationRules = sync.OnceValue(func() []apiwrite.FieldRules {
	var rules []apiwrite.FieldRules
	for _, rule := range application.SharedRules() {
		switch rule.Name {
		case "install_command", "build_command", "start_command":
			// The form keeps a stored command, and a deployment quotes it.
			continue
		case "domains", "docker_compose", "docker_compose_domains", "noindex_domains", "noindex_domains.*", "http_basic_auth_bcrypt_cost", "http_basic_auth_argon2id_memory_cost", "http_basic_auth_argon2id_time_cost":
			// environment() checks these like PHP.
			continue
		case "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea":
			// The rule is for a new secret.
			continue
		case "build_pack":
			rule = apiwrite.F(rule.Name, "in:nixpacks,railpack,static,dockerfile,dockercompose,dockerimage")
		case "git_repository":
			rule = apiwrite.F(rule.Name, "string", apiwrite.GitRepositoryURL(true))
		case "custom_container_name_prefix":
			// The API makes a slug of it.
			rule.Rules = append(slices.Clone(rule.Rules), pattern("CONTAINER_NAME_PATTERN"))
		}
		rules = append(rules, rule)
	}
	return rules
})

// withLeadingSlash copies the columns for the check, because older applications can have a directory without the slash.
func withLeadingSlash(attributes *apiwrite.Map) *apiwrite.Map {
	checked := fields(attributes, attributes.Keys()...)
	for _, field := range []string{"base_directory", "publish_directory"} {
		if directory, ok := attributes.Get(field).(string); ok {
			checked.Set(field, "/"+strings.TrimLeft(directory, "/"))
		}
	}
	return checked
}

// previewRules are the rules of an application for the same values of a preview.
var previewRules = sync.OnceValue(func() []apiwrite.FieldRules {
	var rules []apiwrite.FieldRules
	for _, rule := range application.SharedRules() {
		switch rule.Name {
		case "docker_registry_image_tag":
			rules = append(rules, rule)
		case "git_commit_sha":
			rules = append(rules, apiwrite.F("approved_commit", rule.Rules...), apiwrite.F("pending_approval_commit", rule.Rules...))
		}
	}
	return rules
})

// gitSources accepts only http and https URLs. The target may not reach the host yet, so nothing resolves it here:
// each later request checks the address.
func (v *validator) gitSources(bundle *apiwrite.Map) {
	web := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if text, ok := value.(string); ok && !compose.ValidDomain(text) {
			return []string{"The :attribute must use the http or https scheme."}
		}
		return nil
	})
	for _, key := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		for _, source := range items(bundle.Get(key)) {
			for _, field := range []string{"html_url", "api_url"} {
				v.check(key+"."+source.key+"."+field, source.Get(field), "nullable", "string", "url", web)
			}
			v.stored(key+"."+source.key, source.Map, apiwrite.F("custom_user", "nullable|string|max:255"), apiwrite.F("custom_port", "nullable|integer|min:1|max:65535"))
		}
	}
}

// storages checks the endpoints as the API does, because this instance connects to them.
func (v *validator) storages(bundle *apiwrite.Map) {
	bucket := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if text, ok := value.(string); ok && outbound.ValidBucketName(text) {
			return nil
		}
		return []string{"The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format."}
	})
	for _, storage := range items(bundle.Get("s3_storages")) {
		kind := storageType(storage.Get("type"))
		rules := []apiwrite.FieldRules{apiwrite.F("endpoint", "required", "string", "max:255",
			v.safeURL(outbound.Rule{Schemes: storageprobe.Schemes(kind)}))}
		if kind == "s3" {
			rules = append(rules, apiwrite.F("bucket", "required", bucket))
		}
		for _, message := range all(apiwrite.Input{Map: storage.Map}.Validate(nil, rules...)) {
			v.errors = append(v.errors, "s3_storages."+storage.key+": "+message)
		}
	}
}

// storageType is the type of a backup storage. Bundles of older instances have none, because they had only S3.
func storageType(value any) string {
	if kind := apiwrite.String(value); storageprobe.Label(kind) != "" {
		return kind
	}
	return "s3"
}

func (v *validator) certificates(bundle *apiwrite.Map) {
	for _, certificate := range items(bundle.Get("ssl_certificates")) {
		where := "ssl_certificates." + certificate.key + "."
		for _, field := range []string{"ssl_certificate", "ssl_private_key"} {
			if certs.IsFilePath(certificate.Get(field)) {
				v.errors = append(v.errors, "The "+where+field+" must be PEM content, not a file path.")
			}
		}
		v.path(where+"configuration_dir", certificate.Get("configuration_dir"))
		v.path(where+"mount_path", certificate.Get("mount_path"))
		// Coolify makes the certificate again from these names.
		name := certificate.Get("common_name")
		if name != nil && name != "" && !certs.ValidCommonName(name) {
			v.errors = append(v.errors, "The "+where+"common_name is not a valid certificate name.")
		} else if text, ok := name.(string); ok && text != "" && !apiwrite.Bool(certificate.Get("is_ca_certificate")) && !certs.ValidAlternativeName("DNS:"+text) {
			v.errors = append(v.errors, "The "+where+"common_name must be a valid DNS name for a server certificate.")
		}
		names := certificate.Get("subject_alternative_names")
		if names != nil && !(phpvalue.IsArray(names) && isSequential(names)) {
			v.errors = append(v.errors, "The "+where+"subject_alternative_names must be a list.")
			continue
		}
		for i, name := range phpvalue.ArrayItems(names) {
			if !certs.ValidAlternativeName(name) {
				v.errors = append(v.errors, fmt.Sprintf("The %ssubject_alternative_names.%d is not a valid subject alternative name.", where, i))
			}
		}
	}
}

func (v *validator) environment(where string, environment item) {
	for _, app := range items(environment.Get("applications")) {
		at1 := where + ".applications." + app.key
		attributes := asMap(app.Get("attributes"))
		v.domains(at1+".fqdn", attributes.Get("fqdn"))
		v.composeDomains(at1+".docker_compose_domains", attributes.Get("docker_compose_domains"))
		v.mounts(at1, app)
		v.tasks(at1, app)
		// Coolify hashes the basic auth password with these costs itself.
		for _, cost := range [][2]string{{"http_basic_auth_bcrypt_cost", "min:4|max:14"}, {"http_basic_auth_argon2id_memory_cost", "min:8192|max:262144"}, {"http_basic_auth_argon2id_time_cost", "min:1|max:12"}} {
			v.check(at1+".attributes."+cost[0], attributes.Get(cost[0]), "nullable|integer|"+cost[1])
		}
		v.stored(at1+".attributes", withLeadingSlash(attributes), applicationRules()...)
		v.stored(at1+".settings", asMap(app.Get("settings")), applicationRules()...)
		v.compose(at1+".attributes", attributes)
		for _, preview := range items(app.Get("previews")) {
			at2 := at1 + ".previews." + preview.key
			v.domains(at2+".fqdn", preview.Get("fqdn"))
			v.composeDomains(at2+".docker_compose_domains", preview.Get("docker_compose_domains"))
			v.stored(at2, preview.Map, previewRules()...)
			v.mounts(at2, preview)
		}
		v.partDatabases(at1, app)
	}
	for _, database := range items(environment.Get("databases")) {
		at1 := where + ".databases." + database.key
		attributes := asMap(database.Get("attributes"))
		v.ports(at1, attributes)
		if kind := databaseKind(database.Map); kind != "" {
			v.stored(at1+".attributes", attributes, databases.StoredRules(kind)...)
		}
		for _, script := range items(attributes.Get("init_scripts")) {
			where := at1 + ".attributes.init_scripts." + script.key + ".filename"
			if err := proxy.CheckFileName(apiwrite.String(script.Get("filename")), where); err != nil {
				v.errors = append(v.errors, err.Error()+changeOnSource)
			}
		}
		v.mounts(at1, database)
		v.backups(at1, database)
	}
	for _, service := range items(environment.Get("services")) {
		at1 := where + ".services." + service.key
		v.compose(at1+".attributes", asMap(service.Get("attributes")))
		v.tasks(at1, service)
		for _, app := range items(service.Get("applications")) {
			at2 := at1 + ".applications." + app.key
			v.partName(at2+".name", app)
			domains := app.Get("fqdn")
			if attributes := asMap(app.Get("attributes")); attributes.Has("fqdn") {
				domains = attributes.Get("fqdn")
			}
			v.domains(at2+".fqdn", domains)
			v.storedPart(at2, app, resolverRule, apiwrite.F("redirect", "in:both,www,non-www"))
			v.mounts(at2, app)
		}
		v.partDatabases(at1, service)
	}
}

// partDatabases are the databases of a service, or of the Compose file of an application.
func (v *validator) partDatabases(where string, owner item) {
	for _, database := range items(owner.Get("databases")) {
		at1 := where + ".databases." + database.key
		v.partName(at1+".name", database)
		v.storedPart(at1, database, apiwrite.F("public_port", "nullable|integer|between:1,65535"))
		v.mounts(at1, database)
		v.backups(at1, database)
	}
}

// storedPart checks the columns of a part of a service. Older bundles have them in the part itself.
func (v *validator) storedPart(where string, part item, rules ...apiwrite.FieldRules) {
	columns := part.Map
	if attributes := asMap(part.Get("attributes")); attributes.Len() > 0 {
		where, columns = where+".attributes", attributes
	}
	v.stored(where, columns, rules...)
}

// compose is checkCompose(): the check of a Compose file that a user saves or that Coolify reads from a repository.
func (v *validator) compose(where string, attributes *apiwrite.Map) {
	for _, field := range []string{"docker_compose_raw", "docker_compose"} {
		value := attributes.Get(field)
		if value == nil || value == "" {
			continue
		}
		if text, ok := value.(string); !ok {
			v.errors = append(v.errors, where+"."+field+" must be a string.")
		} else if err := compose.Validate(text); err != nil {
			v.errors = append(v.errors, where+"."+field+": "+err.Error()+changeOnSource)
		}
	}
}

// partName is the start of a container name, which Coolify writes into Compose files, commands and the proxy configuration.
func (v *validator) partName(where string, part item) {
	name := phpvalue.At(part.Map, "attributes", "name")
	if !apiwrite.Bool(name) {
		name = part.Get("name")
	}
	v.check(where, name, "nullable", "string", "max:255", pattern("CONTAINER_NAME_PATTERN"))
}

func (v *validator) domains(where string, value any) {
	if apiwrite.Blank(value) {
		return
	}
	text, ok := value.(string)
	if !ok {
		v.errors = append(v.errors, where+": The domains field must be a string.")
		return
	}
	for _, message := range compose.DomainErrors(text) {
		v.errors = append(v.errors, where+": "+message)
	}
}

func (v *validator) composeDomains(where string, value any) {
	if text, ok := value.(string); ok {
		value, _ = apiwrite.Decode([]byte(text))
	}
	services := asMap(value)
	for _, name := range services.Keys() {
		v.domains(where+"."+name+".domain", phpvalue.At(services.Get(name), "domain"))
	}
}

func (v *validator) path(where string, value any) {
	if value == nil || value == "" {
		return
	}
	text, ok := value.(string)
	if !ok {
		v.errors = append(v.errors, where+" must be a string.")
	} else if err := dockerconf.ShellSafePath(text, where); err != nil {
		v.errors = append(v.errors, err.Error())
	}
}

func (v *validator) cron(where string, value any) {
	if value == nil {
		return
	}
	if text, ok := value.(string); !ok || !apiwrite.ValidateCron(text) {
		v.errors = append(v.errors, where+" is not a valid cron expression or frequency.")
	}
}

func (v *validator) mounts(where string, resource item) {
	for _, volume := range items(resource.Get("persistent_storages")) {
		v.path(where+".persistent_storages."+volume.key+".mount_path", volume.Get("mount_path"))
		v.path(where+".persistent_storages."+volume.key+".host_path", volume.Get("host_path"))
		if name := volume.Get("name"); !flag(volume.Map, "is_external", false) || !compose.ValidExternalVolumeName(apiwrite.String(name)) {
			v.stored(where+".persistent_storages."+volume.key, volume.Map, apiwrite.F("name", apiwrite.RulesOf("volumeNameRules(required: false)")...))
		}
	}
	for _, file := range items(resource.Get("file_storages")) {
		v.path(where+".file_storages."+file.key+".fs_path", file.Get("fs_path"))
		v.path(where+".file_storages."+file.key+".mount_path", file.Get("mount_path"))
	}
}

func (v *validator) tasks(where string, resource item) {
	for _, task := range items(resource.Get("scheduled_tasks")) {
		at1 := where + ".scheduled_tasks." + task.key
		v.check(at1+".command", task.Get("command"), "required", "string")
		v.check(at1+".container", task.Get("container"), "nullable", "string", "max:255", pattern("CONTAINER_NAME_PATTERN"))
		frequency := task.Get("frequency")
		if frequency == nil {
			frequency = ""
		}
		v.cron(at1+".frequency", frequency)
		v.check(at1+".disabled_reason", task.Get("disabled_reason"), "nullable", "string", "max:1000")
	}
}

func (v *validator) backups(where string, database item) {
	for _, backup := range items(database.Get("scheduled_backups")) {
		v.cron(where+".scheduled_backups."+backup.key+".frequency", backup.Get("frequency"))
		v.path(where+".scheduled_backups."+backup.key+".databases_to_backup", backup.Get("databases_to_backup"))
	}
}

var singlePort = regexp.MustCompile(`^\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?\n?$`)

// ports refuses values that are not ports, because they reach the Compose file. Older databases were saved before the
// UI checked them, so it accepts more than the UI.
func (v *validator) ports(where string, attributes *apiwrite.Map) {
	if attributes.Has("public_port") {
		v.check(where+".public_port", attributes.Get("public_port"), "nullable", "integer", "between:1,65535")
	}
	mappings := attributes.Get("ports_mappings")
	if mappings == nil {
		return
	}
	text, ok := mappings.(string)
	if !ok {
		v.errors = append(v.errors, where+".ports_mappings must be a string.")
		return
	}
	valid := apiwrite.PatternOf("PORT_MAPPINGS_PATTERN")
	for mapping := range strings.SplitSeq(text, ",") {
		if mapping = strings.Trim(mapping, " \t"); mapping != "" && !singlePort.MatchString(mapping) && !valid.Match(mapping) {
			v.errors = append(v.errors, where+".ports_mappings must be a comma-separated list of port mappings (e.g. 5432:5432,127.0.0.1:8080:80/udp).")
			return
		}
	}
}

// validateServer is assertValidServerPayload(): the connection fields get the rules of the create server API.
func validateServer(server *apiwrite.Map) *apiwrite.Errors {
	return apiwrite.Input{Map: server}.Validate(apiwrite.Messages{"attributes.ip": "server.ip", "attributes.port": "server.port", "attributes.user": "server.user"},
		apiwrite.F("name", "nullable|string|max:255"),
		apiwrite.F("ip", "required", "string", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("port", "required|integer|between:1,65535"),
		apiwrite.F("user", apiwrite.RulesOf("serverUsernameRules(required: false)")...))
}
