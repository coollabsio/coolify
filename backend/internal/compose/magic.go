package compose

import (
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// serviceVariable is the result of parseServiceEnvironmentVariable() for a
// SERVICE_URL_<service>_<port> or SERVICE_FQDN_<service>_<port> key.
type serviceVariable struct{ service, port string }

func isServiceURLKey(key string) bool { return hasAnyPrefix(key, "SERVICE_URL_", "SERVICE_FQDN_") }

func parseServiceVariable(key string) serviceVariable {
	var parsed serviceVariable
	if last := afterLast(key, "_"); phpvalue.IsDigits(last) {
		parsed.port = last
	}
	if isServiceURLKey(key) {
		parsed.service = phpvalue.ASCIILower(serviceNameInKey(key))
	}
	return parsed
}

// serviceNameInKey returns the service name of the key with its original case.
func serviceNameInKey(key string) string {
	name := withoutURLPrefix(key)
	if phpvalue.IsDigits(afterLast(key, "_")) {
		return beforeLast(name, "_")
	}
	return name
}

func withoutURLPrefix(key string) string {
	if name, ok := strings.CutPrefix(key, "SERVICE_URL_"); ok {
		return name
	}
	return strings.TrimPrefix(key, "SERVICE_FQDN_")
}

// magicCommand is parseCommandFromMagicEnvVariable(): "PASSWORD_64" for SERVICE_PASSWORD_64_NAME.
func magicCommand(key string) string {
	switch strings.Count(key, "_") {
	case 2:
		return beforeLast(after(key, "SERVICE_"), "_")
	case 3:
		if hasAnyPrefix(key, "SERVICE_FQDN", "SERVICE_URL") {
			return before(after(key, "SERVICE_"), "_")
		}
		return beforeLast(after(key, "SERVICE_"), "_")
	}
	return ""
}

func isGeneratedMagic(key string) bool {
	return strings.HasPrefix(key, "SERVICE_") && (slices.Contains(tokenCommands, magicCommand(key)) || secretSizes[magicCommand(key)] != 0)
}

// addMagicNames collects the SERVICE_ variables that the environment reads, in order.
func addMagicNames(environment, names *php.Array) {
	for _, key := range environment.Keys() {
		for _, name := range magicNames(text(environment.Get(key))) {
			names.Set(name, "")
		}
	}
}

func isCoolifyVariable(key string) bool {
	switch key {
	case "COOLIFY_RESOURCE_UUID", "COOLIFY_CONTAINER_NAME", "COOLIFY_BRANCH", "COOLIFY_URL", "COOLIFY_FQDN",
		"COOLIFY_APP_NAME", "COOLIFY_PROJECT_NAME", "COOLIFY_ENVIRONMENT_NAME", "COOLIFY_SERVER_IP":
		return true
	}
	return false
}

// readsCoolifyVariable tells whether the value starts with a reference to a variable that Coolify sets.
func readsCoolifyVariable(value string) bool {
	name, ok := strings.CutPrefix(value, "$")
	name = strings.TrimPrefix(name, "{")
	return ok && isCoolifyVariable(name[:nameLength(name)])
}
