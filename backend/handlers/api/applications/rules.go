package applications

import (
	"slices"

	"app/internal/apiwrite"
)

// merge is array_merge($rules, $more): a rule replaces the one with its name in place.
func merge(rules []apiwrite.FieldRules, more ...apiwrite.FieldRules) []apiwrite.FieldRules {
	for _, rule := range more {
		i := slices.IndexFunc(rules, func(r apiwrite.FieldRules) bool { return r.Name == rule.Name })
		if i < 0 {
			rules = append(rules, rule)
			continue
		}
		rules[i] = rule
	}
	return rules
}

var composeDomainMessages = apiwrite.Messages{
	"docker_compose_domains.*.array": "An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.",
}

func composeDomainRules() []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("docker_compose_domains", "array|nullable"),
		apiwrite.F("docker_compose_domains.*", "array:name,domain,redirect"),
		apiwrite.F("docker_compose_domains.*.name", "string|required"),
		apiwrite.F("docker_compose_domains.*.domain", apiwrite.RulesOf("applicationDomainRules()")),
		apiwrite.F("docker_compose_domains.*.redirect", "nullable|string|in:www,non-www,both"),
	}
}
