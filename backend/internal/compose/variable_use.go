package compose

import (
	"slices"

	"app/internal/compose/php"
)

// VariableUse is the reason of isEnvironmentVariableUsedInDockerCompose(), or "" when no service uses the variable.
func VariableUse(source, key string) string {
	document, err := ParseDocument(source)
	if err != nil || php.Blank(source) {
		return ""
	}
	services, _ := get(document, "services").(*php.Array)
	for _, name := range services.Keys() {
		environment, ok := get(services.Get(name), "environment").(*php.Array)
		if !ok {
			continue
		}
		for _, variable := range environment.Keys() {
			if variable == any(key) {
				return "Environment variable '" + key + "' is used directly in the Docker Compose file."
			}
		}
		for _, variable := range environment.Keys() {
			if value, ok := environment.Get(variable).(string); ok && slices.Contains(References(value), key) {
				return "Environment variable '" + key + "' is referenced in the Docker Compose file."
			}
		}
	}
	return ""
}
