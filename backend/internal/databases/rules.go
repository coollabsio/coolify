package databases

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
)

// SharedRules are the rules for the fields of all engines.
func SharedRules() []apiwrite.FieldRules {
	rules := append(baseRules(), apiwrite.ResourceLimitRules()...)
	return append(rules, apiwrite.F("instant_deploy", "boolean"))
}

func baseRules() []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("image", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat)),
		apiwrite.F("is_public", "boolean"),
		apiwrite.F("public_port", "nullable|integer|min:1|max:65535"),
		apiwrite.F("public_port_timeout", "integer|nullable|min:1"),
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
	e, rules := EngineNamed(strings.TrimPrefix(kind, "standalone_")), baseRules()
	// Keep the existing import rules for older stored limits.
	rules = append(rules,
		apiwrite.F("limits_memory", "string"),
		apiwrite.F("limits_memory_swap", "string"),
		apiwrite.F("limits_memory_swappiness", "numeric"),
		apiwrite.F("limits_memory_reservation", "string"),
		apiwrite.F("limits_cpus", apiwrite.RulesOf("cpuLimitRules()")...),
		apiwrite.F("limits_cpuset", append([]any{"nullable"}, apiwrite.RulesOf("cpusetRules()")...)...),
		apiwrite.F("limits_cpu_shares", "numeric"),
		apiwrite.F("instant_deploy", "boolean"),
	)
	rules = append(rules, apiwrite.F("custom_docker_run_options", apiwrite.RulesOf("shellSafeCommandRules(2000)")...))
	for i, f := range e.fields {
		if f.rules == fileNames {
			rules = append(rules, e.Rules()[i])
		}
	}
	if modes := SSLModes[string(e.Name)]; modes != nil {
		rules = append(rules, apiwrite.F("ssl_mode", SSLModeRule(modes)))
	}
	return slices.DeleteFunc(rules, func(rule apiwrite.FieldRules) bool {
		return slices.Contains([]string{"name", "description", "public_port"}, rule.Name)
	})
}
