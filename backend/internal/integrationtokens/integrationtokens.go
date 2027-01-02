// Package integrationtokens validates, checks, saves and deletes the integration tokens of a team: DNS providers and
// secret managers.
package integrationtokens

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// Token has the validated fields of an integration token. An empty Secret keeps the saved one.
type Token struct {
	Provider, Name, Secret string
	Capabilities           []string
	Metadata               *apiwrite.Map
	Automatic, Proxied     bool
	Access                 *Access
}

// Store is CreateIntegrationToken::handle().
func Store(c *apiwrite.Call, team int64, in Token) (*models.IntegrationToken, error) {
	metadata, forDNS := filledOnly(in.Metadata), IsDNSProvider(in.Provider)
	if in.Access != nil && in.Access.Form {
		selected, err := existingUUIDs(c.Ctx, team, in.Access.Selected)
		if err != nil {
			return nil, err
		}
		// A deletion during the provider check must fail validation, as in CreateIntegrationToken.
		in.Access = &Access{Selected: selected}
	}
	if forDNS {
		setFlags(metadata, in.Provider, in.Automatic, in.Proxied)
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if err := checkToken(c, in.Provider, in.Secret, in.Capabilities, metadata); err != nil {
		return nil, err
	}
	create := func() (*models.IntegrationToken, error) {
		return models.Create[models.IntegrationToken](c.Ctx, apiwrite.M("team_id", team, "provider", in.Provider, "name", in.Name, "token", in.Secret,
			"capabilities", phpvalue.AnyList(in.Capabilities), "metadata", orNull(metadata)))
	}
	if !forDNS {
		token, err := create()
		if err != nil {
			return nil, err
		}
		_, _, err = syncAccess(c, token, in.Access)
		return token, err
	}
	return saveWithZones(c, in.Provider, in.Secret, create)
}

// saveWithZones saves a token together with its DNS zones. The provider sends
// the zones first, so a token without zone access is never stored.
func saveWithZones(c *apiwrite.Call, provider, secret string, save func() (*models.IntegrationToken, error)) (*models.IntegrationToken, error) {
	manager := dns.New(c.Unit)
	zones, err := manager.FetchZones(provider, secret)
	if err != nil {
		return nil, ProviderError(provider, err)
	}
	token, err := save()
	if err != nil {
		return nil, err
	}
	_, err = manager.StoreZones(token, zones)
	return token, err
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
func Flags(token *models.IntegrationToken) (automatic, proxied bool) {
	metadata := phpArray(token.Metadata.Decode())
	return IsDNSProvider(token.Provider) && metadata.Get("automatic_dns") != false, token.Provider == "cloudflare" && metadata.Get("proxied_dns") == true
}

// connectionFields are the settings that decide where or how the secret is sent.
var connectionFields = map[string][]string{"vault": {"base_url", "namespace"}, "infisical": {"base_url", "client_id"}}

// Change is UpdateIntegrationToken::handle(). source is the first part of the audit events.
func Change(c *apiwrite.Call, token *models.IntegrationToken, in Token, source string) error {
	provider := token.Provider
	forDNS := IsDNSProvider(provider)
	stored := phpArray(token.Metadata.Decode())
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
	newCapabilities := !slices.Equal(slices.Sorted(slices.Values(capabilities)), slices.Sorted(slices.Values(CapabilityList(token.Capabilities.Decode()))))
	if !rotated {
		secret = token.Token.Text(c.Crypt)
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
	updates := apiwrite.M("name", in.Name, "capabilities", phpvalue.AnyList(capabilities), "metadata", orNull(metadata))
	if rotated {
		updates.Set("token", secret)
	}
	var previous, current []string
	update := func() (*models.IntegrationToken, error) {
		locked, err := models.LoadOwned[models.IntegrationToken](c.Ctx, token.TeamID, "id=$2", token.ID)
		if err != nil {
			return nil, err
		}
		if locked == nil {
			return nil, apiwrite.FailMessage(400, "This integration token was deleted.")
		}
		*token = *locked
		previous, current, err = syncAccess(c, token, in.Access)
		if err != nil {
			return nil, err
		}
		return token, models.Update(c.Ctx, token, updates)
	}
	var err error
	if forDNS && (rotated || newCapabilities) {
		_, err = saveWithZones(c, provider, secret, update)
	} else {
		_, err = update()
	}
	if err != nil {
		return err
	}
	context := integrationContext(token)
	context.Set("rotated", rotated)
	context.Set("connection_changed_fields", changed)
	if !equalAccess(previous, current) {
		context.Set("previous_environment_uuids", AuditAccess(previous))
		context.Set("environment_uuids", AuditAccess(current))
	}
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

func integrationContext(token *models.IntegrationToken) *apiwrite.Map {
	return apiwrite.M("team_id", token.TeamID, "integration_token_uuid", token.UUID, "integration_token_name", token.Name, "provider", token.Provider)
}

// Remove is DeleteIntegrationToken::handle(). It returns why the token was not deleted.
func Remove(c *apiwrite.Call, token *models.IntegrationToken, source string) (blocker string, err error) {
	for _, blocker := range []struct {
		table   sqltext.SQL
		message string
	}{
		{"secret_manager_links", "This token is used by one or more resources as a secret manager source. Remove those links first."},
		{"managed_dns_records", "This token manages DNS records. Remove those domains or records first."},
	} {
		used, err := c.Exists(blocker.table+" WHERE integration_token_id=$1", token.ID)
		if err != nil {
			return "", err
		}
		if used {
			return blocker.message, nil
		}
	}
	if err := models.Delete(c.Ctx, token); err != nil {
		return "", err
	}
	return "", c.Audit(source+".integration_token.deleted", integrationContext(token))
}
