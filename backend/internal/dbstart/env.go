package dbstart

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/secretmanager"
)

func escapeDollar(value string) string { return strings.ReplaceAll(value, "$", "$$") }

// interpolates is environmentVariableAllowsInterpolation(): only plain values can use $VAR of Docker Compose.
func (v variable) interpolates() bool {
	start := php.TrimLeft(v.value)
	document := (strings.HasPrefix(start, "{") || strings.HasPrefix(start, "[")) && php.ValidJSON(v.value)
	return !document && !apiwrite.Bool(v.record.Raw("is_literal")) && !apiwrite.Bool(v.record.Raw("is_multiline"))
}

// listed is formatEnvironmentVariableValue(): the value for the environment list of a Compose file.
func (v variable) listed() string {
	switch {
	case v.secret:
		return secretmanager.ComposeFile(v.value)
	case !v.exact:
		return envvars.LegacyEscaped(v.record, v.value)
	case v.interpolates():
		return v.value
	}
	return escapeDollar(v.value)
}

// inFile is formatComposeFileValue(): the value for the command or the health check. A Redis password never interpolates.
func (v variable) inFile() string {
	if v.secret {
		return secretmanager.ComposeFile(v.value)
	}
	if v.exact && v.key == "REDIS_PASSWORD" {
		return escapeDollar(v.value)
	}
	if !v.exact || v.interpolates() {
		return v.value
	}
	return escapeDollar(v.value)
}

// environment is the environment list of a Compose service.
type environment []string

func (e *environment) add(key, value string) { *e = append(*e, key+"="+value) }

func (e environment) has(key string) bool {
	return slices.ContainsFunc(e, func(line string) bool {
		name, _, _ := strings.Cut(line, "=")
		return name == key
	})
}

// fallback adds a variable unless the user defined it.
func (e *environment) fallback(key, value string) {
	if !e.has(key) {
		e.add(key, value)
	}
}

// coolify adds the variables that every resource gets.
func (e *environment) coolify(db *Database) {
	defined := slices.Clone(*e)
	add := func(key, value string) {
		if !defined.has(key) {
			e.add(key, escapeDollar(value))
		}
	}
	add("COOLIFY_RESOURCE_UUID", db.UUID())
	add("COOLIFY_CONTAINER_NAME", db.UUID())
	if db.Raw("include_coolify_default_variables") == false {
		return
	}
	add("COOLIFY_APP_NAME", db.Text("name"))
	add("COOLIFY_PROJECT_NAME", db.project)
	add("COOLIFY_ENVIRONMENT_NAME", db.environment)
	add("COOLIFY_SERVER_IP", db.server.IP)
}
