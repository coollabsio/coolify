// Package apiwritedatabases ports the write actions of DatabasesController for
// the standalone databases. One table describes the ten engines.
package apiwritedatabases

import (
	"encoding/base64"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
)

type rules string

const (
	identifier rules = "databaseIdentifierRules(required: false)"
	password   rules = "databasePasswordRules(required: false)"
	text       rules = "string"
	config     rules = "config" // Base64 in the request, plain text in the column.
	fileNames  rules = "sqlite_databases"
)

type field struct {
	name  string
	rules rules
}

type engine struct {
	name    string // In the route, the name of a new database and the audit event.
	image   string // Set by the create function. The other engines use the default of the column.
	secrets []string
	fields  []field
	// bare is a create reply with only the uuid.
	bare bool
	// backups is $database->isBackupSolutionAvailable(). databaseName is the
	// column with the database that a schedule backs up by default.
	backups      bool
	databaseName string
}

var engines = []engine{
	{name: "postgresql", image: "postgres:19-alpine", secrets: []string{"postgres_password"}, backups: true, databaseName: "postgres_db", fields: []field{
		{"postgres_user", identifier}, {"postgres_password", password}, {"postgres_db", identifier},
		{"postgres_initdb_args", text}, {"postgres_host_auth_method", text}, {"postgres_conf", config}}},
	{name: "mysql", secrets: []string{"mysql_root_password", "mysql_password"}, backups: true, databaseName: "mysql_database", fields: []field{
		{"mysql_root_password", password}, {"mysql_password", password}, {"mysql_user", identifier}, {"mysql_database", identifier}, {"mysql_conf", config}}},
	{name: "mariadb", secrets: []string{"mariadb_root_password", "mariadb_password"}, backups: true, databaseName: "mariadb_database", fields: []field{
		{"mariadb_conf", config}, {"mariadb_root_password", password}, {"mariadb_user", identifier}, {"mariadb_password", password}, {"mariadb_database", identifier}}},
	{name: "mongodb", backups: true, secrets: []string{"mongo_initdb_root_password"}, fields: []field{
		{"mongo_conf", config}, {"mongo_initdb_root_username", identifier}, {"mongo_initdb_root_password", password}, {"mongo_initdb_database", identifier}}},
	{name: "redis", fields: []field{{"redis_password", password}, {"redis_conf", config}}},
	{name: "keydb", secrets: []string{"keydb_password"}, fields: []field{{"keydb_password", password}, {"keydb_conf", config}}},
	{name: "dragonfly", secrets: []string{"dragonfly_password"}, bare: true, fields: []field{{"dragonfly_password", password}}},
	{name: "clickhouse", secrets: []string{"clickhouse_admin_password"}, backups: true, databaseName: "clickhouse_db", fields: []field{
		{"clickhouse_admin_user", identifier}, {"clickhouse_admin_password", password}}},
	{name: "influxdb", secrets: []string{"influxdb_admin_password", "influxdb_admin_token"}, backups: true, databaseName: "influxdb_bucket", fields: []field{
		{"influxdb_admin_user", identifier}, {"influxdb_admin_password", password}, {"influxdb_admin_token", password},
		{"influxdb_org", identifier}, {"influxdb_bucket", identifier}}},
	{name: "sqlite", backups: true, image: "peakimages/sqlite:3.55.0-v0.4.0", bare: true, fields: []field{{"sqlite_databases", fileNames}}},
}

// Engines are the names in the create routes.
func Engines() []string {
	names := make([]string, len(engines))
	for i, e := range engines {
		names[i] = e.name
	}
	return names
}

func engineOf(rec *apiwrite.Record) engine {
	return engineNamed(strings.TrimPrefix(rec.Model.Type, "standalone_"))
}

func engineNamed(name string) engine {
	return engines[slices.IndexFunc(engines, func(e engine) bool { return e.name == name })]
}

// kind is the snake case name of the model.
func (e engine) kind() string { return "standalone_" + e.name }

// databaseType is $database->type().
func databaseType(rec *apiwrite.Record) string { return "standalone-" + engineOf(rec).name }

func (e engine) rules() []apiwrite.FieldRules {
	var out []apiwrite.FieldRules
	for _, f := range e.fields {
		switch f.rules {
		case text, config:
			out = append(out, apiwrite.F(f.name, "string"))
		case fileNames:
			out = append(out, apiwrite.F(f.name, "string", "max:255", "regex:/^[A-Za-z0-9][A-Za-z0-9._-]*(,[A-Za-z0-9][A-Za-z0-9._-]*)*$/"))
		default:
			out = append(out, apiwrite.F(f.name, apiwrite.RulesOf(string(f.rules))...))
		}
	}
	return out
}

func (e engine) fieldNames() []string {
	names := make([]string, len(e.fields))
	for i, f := range e.fields {
		names[i] = f.name
	}
	return names
}

var limits = []string{"limits_memory", "limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation", "limits_cpus", "limits_cpuset", "limits_cpu_shares"}

// columns are the fields of a request that all engines share, in the order of PHP.
func (e engine) columns() []string {
	out := []string{"name", "description", "image"}
	if e.public() {
		out = append(out, "public_port", "public_port_timeout", "is_public")
	}
	return append(out, limits...)
}

// public reports whether the engine can have a public port.
func (e engine) public() bool { return e.name != "sqlite" }

// decodeConfig replaces the base64 text of the configuration file.
func (e engine) decodeConfig(in apiwrite.Input) error {
	for _, f := range e.fields {
		if f.rules != config || !in.Has(f.name) {
			continue
		}
		encoded, isText := in.Get(f.name).(string)
		plain, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if !isText || err != nil || strings.ContainsAny(encoded, "\r\n") || !utf8.Valid(plain) {
			return apiwrite.InvalidField(f.name, "The "+f.name+" should be base64 encoded.")
		}
		in.Set(f.name, string(plain))
	}
	return nil
}

// only is $request->only($fields): the present fields, in the order of the list.
func only(in apiwrite.Input, fields []string) *apiwrite.Map {
	out := apiwrite.M()
	for _, name := range fields {
		if in.Has(name) {
			out.Set(name, in.Get(name))
		}
	}
	return out
}

// sharedRules are the rules for the fields of all engines.
func sharedRules(port string) []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("image", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat)),
		apiwrite.F("is_public", "boolean"),
		apiwrite.F("public_port", port),
		apiwrite.F("public_port_timeout", "integer|nullable|min:1"),
		apiwrite.F("limits_memory", "string"),
		apiwrite.F("limits_memory_swap", "string"),
		apiwrite.F("limits_memory_swappiness", "numeric"),
		apiwrite.F("limits_memory_reservation", "string"),
		apiwrite.F("limits_cpus", apiwrite.RulesOf("cpuLimitRules()")...),
		apiwrite.F("limits_cpuset", append([]any{"nullable"}, apiwrite.RulesOf("cpusetRules()")...)...),
		apiwrite.F("limits_cpu_shares", "numeric"),
		apiwrite.F("instant_deploy", "boolean"),
	}
}

// SSLModes are the SSL modes of each engine that has them, with their labels.
var SSLModes = map[string][][2]string{
	"postgresql": {{"allow", "allow (insecure)"}, {"prefer", "prefer (secure)"}, {"require", "require (secure)"}, {"verify-ca", "verify-ca (secure)"}, {"verify-full", "verify-full (secure)"}},
	"mysql":      {{"PREFERRED", "Prefer (secure)"}, {"REQUIRED", "Require (secure)"}, {"VERIFY_CA", "Verify CA (secure)"}, {"VERIFY_IDENTITY", "Verify Full (secure)"}},
	"mongodb":    {{"allow", "allow (insecure)"}, {"prefer", "prefer (secure)"}, {"require", "require (secure)"}, {"verify-full", "verify-full (secure)"}},
}

func SSLModeRule(modes [][2]string) string {
	names := make([]string, len(modes))
	for i, mode := range modes {
		names[i] = mode[0]
	}
	return "nullable|string|in:" + strings.Join(names, ",")
}

// StoredRules are the rules for the stored columns of a database that reach its Compose file or a file path. An older database
// can have other credentials: the forms keep them, and Go quotes them where it uses them.
func StoredRules(kind string) []apiwrite.FieldRules {
	e, rules := engineNamed(strings.TrimPrefix(kind, "standalone_")), sharedRules("")
	for i, f := range e.fields {
		if f.rules == fileNames {
			rules = append(rules, e.rules()[i])
		}
	}
	if modes := SSLModes[e.name]; modes != nil {
		rules = append(rules, apiwrite.F("ssl_mode", SSLModeRule(modes)))
	}
	return slices.DeleteFunc(rules, func(rule apiwrite.FieldRules) bool { return slices.Contains([]string{"name", "description", "public_port"}, rule.Name) })
}

// removeUnnecessaryFields is removeUnnecessaryFieldsFromRequest().
func removeUnnecessaryFields(in apiwrite.Input) {
	in.Delete(
		"project_uuid", "environment_name", "environment_uuid", "destination_uuid", "server_uuid", "type", "domains",
		"instant_deploy", "github_app_uuid", "gitea_app_uuid", "private_key_uuid", "use_build_server", "use_build_secrets",
		"is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled",
		"connect_to_docker_network", "force_domain_override", "autogenerate_domain", "is_container_label_escape_enabled",
		"is_preserve_repository_enabled", "include_source_commit_in_build", "include_network_hosts_in_build",
		"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled",
		"is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_building_deployments_enabled", "disable_build_cache",
		"inject_build_args_to_dockerfile", "is_env_sorting_enabled", "redact_all_env_values_in_logs",
		"include_coolify_default_variables", "is_pr_deployments_public_enabled", "is_pr_deployments_public_approval_required",
		"use_production_values_in_previews", "stop_grace_period", "rolling_update_drain_seconds", "docker_images_to_keep",
		"is_gzip_enabled", "is_stripprefix_enabled", "is_permanent_redirect_enabled", "traefik_certificate_resolver",
		"is_container_label_readonly_enabled", "is_raw_compose_deployment_enabled", "is_log_drain_enabled", "is_gpu_enabled",
		"gpu_driver", "gpu_count", "gpu_device_ids", "gpu_options", "is_consistent_container_name_enabled",
		"is_image_scan_enabled", "custom_internal_name", "custom_container_name_prefix", "docker_compose_raw", "tags",
	)
}
