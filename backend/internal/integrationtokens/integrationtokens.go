// Package integrationtokens validates, checks, saves and deletes the integration tokens of a team: DNS providers and
// secret managers.
package integrationtokens

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/dns"
)

// Token has the validated fields of an integration token. An empty Secret keeps the saved one.
type Token struct {
	Provider, Name, Secret string
	Capabilities           []string
	Metadata               *apiwrite.Map
	Automatic, Proxied     bool
}

// Store is CreateIntegrationToken::handle().
func Store(c *apiwrite.Call, team int64, in Token) (*apiwrite.Record, error) {
	metadata, forDNS := filledOnly(in.Metadata), IsDNSProvider(in.Provider)
	if forDNS {
		setFlags(metadata, in.Provider, in.Automatic, in.Proxied)
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if err := checkToken(c, in.Provider, in.Secret, in.Capabilities, metadata); err != nil {
		return nil, err
	}
	token := c.New("integration_token")
	if err := token.Fill(apiwrite.M("team_id", team, "provider", in.Provider, "name", in.Name, "token", in.Secret,
		"capabilities", anyList(in.Capabilities), "metadata", orNull(metadata))); err != nil {
		return nil, err
	}
	return token, saveWithZones(c, token, forDNS)
}

// saveWithZones saves a token together with its DNS zones. The provider sends
// the zones first, so a token without zone access is never stored.
func saveWithZones(c *apiwrite.Call, token *apiwrite.Record, sync bool) error {
	if !sync {
		return c.Save(token)
	}
	manager := dns.New(c.Unit)
	zones, err := manager.FetchZones(token)
	if err != nil {
		return ProviderError(token.Text("provider"), err)
	}
	if err := c.Save(token); err != nil {
		return err
	}
	_, err = manager.StoreZones(token, zones)
	return err
}

func setFlags(metadata *apiwrite.Map, provider string, automatic, proxied bool) {
	metadata.Delete("automatic_dns", "proxied_dns")
	if !automatic {
		metadata.Set("automatic_dns", false)
	}
	if provider == "cloudflare" && proxied {
		metadata.Set("proxied_dns", true)
	}
}

// Flags are automaticDnsEnabled() and proxiedDnsEnabled() of a token.
func Flags(token *apiwrite.Record) (automatic, proxied bool) {
	provider, metadata := token.Text("provider"), phpArray(token.Get("metadata"))
	return IsDNSProvider(provider) && metadata.Get("automatic_dns") != false, provider == "cloudflare" && metadata.Get("proxied_dns") == true
}

// connectionFields are the settings that decide where or how the secret is sent.
var connectionFields = map[string][]string{"vault": {"base_url", "namespace"}, "infisical": {"base_url", "client_id"}}

// Change is UpdateIntegrationToken::handle(). source is the first part of the audit events.
func Change(c *apiwrite.Call, token *apiwrite.Record, in Token, source string) error {
	provider := token.Text("provider")
	forDNS := IsDNSProvider(provider)
	stored := phpArray(token.Get("metadata"))
	capabilities, secret, rotated := in.Capabilities, in.Secret, in.Secret != ""
	metadata := filledOnly(in.Metadata)
	if forDNS {
		metadata = phpArray(stored)
		setFlags(metadata, provider, in.Automatic, in.Proxied)
	}
	changed := []string{}
	for _, field := range connectionFields[provider] {
		if apiwrite.String(stored.Get(field)) != apiwrite.String(metadata.Get(field)) {
			changed = append(changed, field)
		}
	}
	if len(changed) > 0 && !rotated {
		message := "Enter the token again when you change the base URL or the namespace."
		if provider == "infisical" {
			message = "Enter the client secret again when you change the base URL or the client ID."
		}
		return apiwrite.InvalidField("token", message)
	}
	newCapabilities := !slices.Equal(slices.Sorted(slices.Values(capabilities)), slices.Sorted(slices.Values(CapabilityList(token.Get("capabilities")))))
	if !rotated {
		secret = token.Text("token")
	}
	if err := c.Commit(); err != nil {
		return err
	}
	if rotated || newCapabilities || !looselyEqual(metadata, stored) {
		if err := checkToken(c, provider, secret, capabilities, metadata); err != nil {
			var refused *invalidURL
			if errors.As(err, &refused) {
				return apiwrite.Invalid(refused.errs)
			}
			return err
		}
	}
	updates := apiwrite.M("name", in.Name, "capabilities", anyList(capabilities), "metadata", orNull(metadata))
	if rotated {
		updates.Set("token", secret)
	}
	if err := token.Fill(updates); err != nil {
		return err
	}
	if err := saveWithZones(c, token, forDNS && (rotated || newCapabilities)); err != nil {
		return err
	}
	context := integrationContext(token)
	context.Set("rotated", rotated)
	context.Set("connection_changed_fields", changed)
	if err := c.Audit(source+".integration_token.updated", context); err != nil {
		return err
	}
	if slices.Contains(changed, "base_url") {
		context := integrationContext(token)
		context.Set("previous_base_url", auditURL(stored.Get("base_url")))
		context.Set("base_url", auditURL(metadata.Get("base_url")))
		if err := c.Audit(source+".integration_token.base_url_changed", context, "warning"); err != nil {
			return err
		}
	}
	return nil
}

func integrationContext(token *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", token.Raw("team_id"), "integration_token_uuid", token.UUID(), "integration_token_name", token.Get("name"), "provider", token.Get("provider"))
}

// Remove is DeleteIntegrationToken::handle(). It returns why the token was not deleted.
func Remove(c *apiwrite.Call, token *apiwrite.Record, source string) (blocker string, err error) {
	for _, blocker := range []struct{ table, message string }{
		{"secret_manager_links", "This token is used by one or more resources as a secret manager source. Remove those links first."},
		{"managed_dns_records", "This token manages DNS records. Remove those domains or records first."},
	} {
		used, err := c.Exists(blocker.table+" WHERE integration_token_id=$1", token.ID())
		if err != nil {
			return "", err
		}
		if used {
			return blocker.message, nil
		}
	}
	if err := c.Delete(token); err != nil {
		return "", err
	}
	return "", c.Audit(source+".integration_token.deleted", integrationContext(token))
}
