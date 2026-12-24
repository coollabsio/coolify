package secretmanager

import (
	"slices"
	"strings"
)

// Sources is referencedSources(): the sources that a value reads.
func Sources(value string) []string {
	var out []string
	for _, reference := range references(value) {
		if !slices.Contains(out, reference.source) {
			out = append(out, reference.source)
		}
	}
	return out
}

// Missing is missingKeys(): the labels that a value reads and secrets does not have.
func Missing(value string, secrets map[string]string) []string {
	var out []string
	for _, reference := range references(value) {
		if _, found := secrets[reference.label()]; !found {
			out = append(out, reference.label())
		}
	}
	return out
}

// Substitute puts secrets, by label, into a value.
func Substitute(value string, secrets map[string]string) string { return substitute(value, secrets) }

// Summary is sourceSummary(): the place of the secrets at the provider.
func (s *Source) Summary() string {
	switch s.Token.Text("provider") {
	case "doppler":
		var parts []string
		for _, part := range []string{s.setting("project", ""), s.setting("config", "")} {
			if part != "" && part != "0" {
				parts = append(parts, part)
			}
		}
		if summary := strings.Trim(strings.Join(parts, "/"), "/"); summary != "" && summary != "0" {
			return summary
		}
		return "token scope"
	case "infisical":
		return s.setting("project_id", "") + "/" + s.setting("environment", "") + s.setting("secret_path", "/")
	case "vault":
		return s.setting("mount", "secret") + "/" + s.setting("path", "")
	}
	return ""
}
