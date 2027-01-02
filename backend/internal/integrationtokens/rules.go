package integrationtokens

import (
	"slices"

	"app/internal/apiwrite"
)

func allowedCapabilities(provider string) string {
	switch {
	case provider == "cloudflare":
		return "dns,tunnel"
	case IsDNSProvider(provider):
		return "dns"
	}
	return "secrets"
}

// TokenRules is UpdateIntegrationToken::rules(). A new token also needs a provider and a secret.
func TokenRules(provider, secret string) []apiwrite.FieldRules {
	f := apiwrite.F
	tunnel := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if list := CapabilityList(value); slices.Contains(list, "tunnel") && !slices.Contains(list, "dns") {
			return []string{"Cloudflare Tunnel also needs the DNS capability."}
		}
		return nil
	})
	token := []any{secret, "string"}
	if provider == "doppler" {
		token = append(token, `regex:/^dp\.(st|sa)\./`)
	}
	rules := []apiwrite.FieldRules{
		f("name", "required|string|max:255"), f("token", token...),
		f("capabilities", "required", "array", "min:1", tunnel), f("capabilities.*", "required", "in:"+allowedCapabilities(provider)),
	}
	switch provider {
	case "infisical":
		rules = append(rules, f("metadata.base_url", "required", "url:http,https"), f("metadata.client_id", "required", "string"))
	case "vault":
		rules = append(rules, f("metadata.base_url", "required", "url:http,https"), f("metadata.namespace", "nullable", "string"))
	default:
		return rules
	}
	return append(rules, f("metadata.timeout", "nullable", "integer", "min:1", "max:300"))
}

// CapabilityList is array_values(array_unique($capabilities)) for text values.
func CapabilityList(value any) []string {
	out := []string{}
	items := phpArray(value)
	for _, key := range items.Keys() {
		if text, ok := items.Get(key).(string); ok && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

// Settings are the settings in metadata that a provider has a rule for.
func Settings(provider string, metadata *apiwrite.Map) *apiwrite.Map {
	switch provider {
	case "infisical":
		return apiwrite.OnlyInOrder(apiwrite.Input{Map: metadata}, []string{"base_url", "client_id", "timeout"}).Map
	case "vault":
		return apiwrite.OnlyInOrder(apiwrite.Input{Map: metadata}, []string{"base_url", "namespace", "timeout"}).Map
	}
	return metadata
}

// Rules is CreateIntegrationToken::rules(), and UpdateIntegrationToken::rules() without a provider in the form.
func Rules(provider string, update bool) []apiwrite.FieldRules {
	if update {
		return TokenRules(provider, "nullable")
	}
	return append([]apiwrite.FieldRules{apiwrite.F("provider", "required|in:cloudflare,hetzner,digitalocean,doppler,infisical,vault")}, TokenRules(provider, "required")...)
}
