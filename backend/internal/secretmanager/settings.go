package secretmanager

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
)

// SettingRules is ResourceSecretManager::settingsRules(): the settings that a source with this token needs.
func SettingRules(token *apiwrite.Record) []apiwrite.FieldRules {
	required := func(names ...string) []apiwrite.FieldRules {
		var out []apiwrite.FieldRules
		for _, name := range names {
			out = append(out, apiwrite.F("settings."+name, "required|string"))
		}
		return out
	}
	switch token.Text("provider") {
	case "doppler":
		// Other Doppler tokens belong to one config.
		if strings.HasPrefix(token.Text("token"), "dp.sa.") {
			return required("project", "config")
		}
	case "infisical":
		return append(required("project_id", "environment"), apiwrite.F("settings.secret_path", "nullable|string"))
	case "vault":
		return required("mount", "path")
	}
	return nil
}

// ReferencedSources are the sources that a value reads, without duplicates.
func ReferencedSources(value string) []string {
	var sources []string
	for _, found := range references(value) {
		if !slices.Contains(sources, found.source) {
			sources = append(sources, found.source)
		}
	}
	return sources
}
