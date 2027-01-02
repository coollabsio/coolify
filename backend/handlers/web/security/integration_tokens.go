package security

import (
	"errors"
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/integrationtokens"
	"app/internal/phptime"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// settingsFields are the keys of metadata that the forms edit.
var settingsFields = []string{"base_url", "client_id", "namespace", "timeout"}

func integrationProps(c *webauth.Context, u *apiwrite.Unit, token *models.IntegrationToken) (inertia.Props, error) {
	rows, err := u.Tx.QueryContext(c, `SELECT id,name,account_name,(SELECT count(*) FROM managed_dns_records r WHERE r.dns_provider_zone_id=z.id)
 FROM dns_provider_zones z WHERE integration_token_id=$1 ORDER BY name`, token.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	zones := []inertia.Props{}
	for rows.Next() {
		var id, records int64
		var name string
		var account *string
		if err := rows.Scan(&id, &name, &account, &records); err != nil {
			return nil, err
		}
		zones = append(zones, inertia.P("id", id, "name", name, "accountName", account, "managedRecordsCount", records))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	metadata, settings := object(token.Metadata.Decode()), inertia.Props{}
	for _, item := range metadata {
		for _, field := range settingsFields {
			if item.Name == field {
				settings = append(settings, item)
			}
		}
	}
	var synced any
	if t, ok := phptime.Parse(apiwrite.String(metadata.Get("zones_synced_at"))); ok {
		synced = phptime.Ago(t, c.App.Now())
	}
	capabilities := token.Capabilities.Decode()
	if capabilities == nil {
		capabilities = []any{}
	}
	name, forDNS := integrationtokens.Provider(token.Provider)
	automatic, proxied := integrationtokens.Flags(token)
	link := func(action string) string {
		return c.Path("security.integration-tokens."+action, "token_uuid", token.UUID)
	}
	return inertia.P("uuid", token.UUID, "name", token.Name, "provider", token.Provider, "providerName", name, "isDnsProvider", forDNS,
		"capabilities", capabilities, "metadata", settings, "automaticDns", automatic, "proxiedDns", proxied, "dnsZonesCount", len(zones), "zones", zones,
		"zonesSyncedAgo", synced, "canUpdate", c.Team.Admin(), "urls", inertia.P("update", link("update"), "zones", link("zones"), "delete", link("destroy"))), nil
}

func IntegrationTokens(c *webauth.Context) (*webauth.Response, error) { return integrationList(c, nil) }

func integrationList(c *webauth.Context, errs inertia.Props) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	var projects []inertia.Props
	err := c.Write(func(u *apiwrite.Unit) error {
		tokens, err := models.ListOwned[models.IntegrationToken](u.Ctx, c.Team.ID, "created_at DESC", "true")
		if err != nil {
			return err
		}
		projects, err = environmentProjects(u, c.Team.ID)
		if err != nil {
			return err
		}
		resources, err := resourcesWithAccess(u, c.Team.ID)
		if err != nil {
			return err
		}
		for _, token := range tokens {
			props, err := integrationProps(c, u, token)
			if err != nil {
				return err
			}
			var access []string
			linked := []inertia.Props{}
			if integrationtokens.IsSecretManager(token.Provider) {
				access, err = integrationtokens.EnvironmentAccess(u.Ctx, token)
				if err != nil {
					return err
				}
				if resources[token.ID] != nil {
					linked = resources[token.ID]
				}
			}
			list = append(list, props.With("environmentAccess", access).With("resourcesWithAccess", linked))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	props := inertia.P("tokens", list, "environmentProjects", projects, "create", createProps(c, "security.integration-tokens.store"),
		"cloudflareTemplateUrls", inertia.P("dns", integrationtokens.CloudflareTemplate(false), "tunnel", integrationtokens.CloudflareTemplate(true)))
	if len(errs) > 0 {
		props = props.With("errors", errs)
	}
	return render(c, "Security/IntegrationTokens", "Integration Tokens", props, nil)
}

// integrationInput has the fields of the form. The provider settings are text, as in the Livewire form.
func integrationInput(c *webauth.Context, secret string) apiwrite.Input {
	in, metadata := c.Form(), apiwrite.M()
	if sent, ok := in.Get("metadata").(*apiwrite.Map); ok {
		for _, field := range settingsFields {
			switch value := sent.Get(field).(type) {
			case nil, []any, *apiwrite.Map:
			default:
				metadata.Set(field, apiwrite.String(value))
			}
		}
	}
	out := apiwrite.Input{Map: apiwrite.M("provider", in.Get("provider"), "name", in.Get("name"), "token", in.Get(secret), "capabilities", in.Get("capabilities"),
		"metadata", metadata, "automaticDns", in.Boolean("automaticDns", false), "proxiedDns", in.Boolean("proxiedDns", false))}
	for _, field := range []string{"environmentAccess", "loadedEnvironmentAccess"} {
		if in.Has(field) {
			out.Set(field, in.Get(field))
		}
	}
	return out
}

func integrationOf(in apiwrite.Input, provider string) integrationtokens.Token {
	capabilities := []string{}
	if list, ok := in.Get("capabilities").([]any); ok {
		for _, capability := range list {
			capabilities = append(capabilities, text(capability))
		}
	}
	metadata := apiwrite.M()
	if _, forDNS := integrationtokens.Provider(provider); !forDNS && provider != "doppler" {
		metadata = integrationtokens.Settings(provider, in.Get("metadata").(*apiwrite.Map))
	}
	var access *integrationtokens.Access
	if integrationtokens.IsSecretManager(provider) {
		access = &integrationtokens.Access{Form: true, Selected: integrationtokens.UUIDs(in.Get("environmentAccess")), Loaded: integrationtokens.UUIDs(in.Get("loadedEnvironmentAccess"))}
	}
	return integrationtokens.Token{Access: access, Provider: provider, Name: in.Text("name"), Secret: in.Text("token"), Capabilities: capabilities, Metadata: metadata,
		Automatic: in.Get("automaticDns") == true, Proxied: in.Get("proxiedDns") == true}
}

func integrationRules(provider string, update bool) []apiwrite.FieldRules {
	rules := integrationtokens.Rules(provider, update)
	if integrationtokens.IsSecretManager(provider) {
		fields := []string{"environmentAccess"}
		if update {
			fields = append(fields, "loadedEnvironmentAccess")
		}
		for _, field := range fields {
			rules = append(rules, apiwrite.F(field, "present|nullable|array|list"), apiwrite.F(field+".*", "string|distinct"))
		}
	}
	return rules
}

func formErrors(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, prop := range webaction.FirstMessages(errs) {
		field, _, _ := strings.Cut(prop.Name, ".")
		if field == "environmentAccess" || field == "loadedEnvironmentAccess" {
			prop.Name = "environmentAccess"
		}
		out = out.With(prop.Name, prop.Value)
	}
	return out
}

var integrationMessages = apiwrite.Messages{"capabilities.required": "Select at least one capability.", "capabilities.min": "Select at least one capability."}

func StoreIntegrationToken(c *webauth.Context) (*webauth.Response, error) {
	return CreateIntegrationToken(c, func(errs inertia.Props) (*webauth.Response, error) {
		c.RenderAs(c.Path("security.integration-tokens"))
		return integrationList(c, errs)
	})
}

// CreateIntegrationToken creates a token from the form of IntegrationTokenCreateForm.svelte. show renders the page of the form.
func CreateIntegrationToken(c *webauth.Context, show func(errs inertia.Props) (*webauth.Response, error)) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	in := integrationInput(c, "token")
	provider := text(in.Get("provider"))
	messages := apiwrite.Messages{"token.regex": "Use a Doppler service token (dp.st.*) or service account token (dp.sa.*)."}
	for key, text := range integrationMessages {
		messages[key] = text
	}
	if errs := in.Validate(messages, integrationRules(provider, false)...); errs.Any() {
		return show(formErrors(errs))
	}
	err := sameTeam(c)
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			token, err := integrationtokens.Store(&apiwrite.Call{Unit: u, R: c.R}, c.Team.ID, integrationOf(in, provider))
			if err != nil {
				return err
			}
			audit := apiwrite.M("team_id", c.Team.ID, "integration_token_uuid", token.UUID,
				"integration_token_name", token.Name, "provider", provider)
			if integrationtokens.IsSecretManager(provider) {
				access, err := integrationtokens.EnvironmentAccess(u.Ctx, token)
				if err != nil {
					return err
				}
				audit.Set("environment_uuids", integrationtokens.AuditAccess(access))
			}
			return u.Audit("ui.integration_token.created", audit)
		})
	}
	if err != nil {
		var invalid *webauth.Invalid
		if errors.As(err, &invalid) && len(invalid.Errors) > 0 {
			return show(inertia.P("environmentAccess", invalid.Errors[0].Message))
		}
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return show(nil)
	}
	c.Flash("integrationTokenAdded", true)
	webshell.FlashToast(c, webshell.Toast("success", "Integration token added successfully."))
	return show(nil)
}

func withIntegration(c *webauth.Context, fn func(call *apiwrite.Call, token *models.IntegrationToken) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		token, err := models.LoadOwned[models.IntegrationToken](u.Ctx, c.Team.ID, "uuid=$2", c.Params["token_uuid"])
		if err != nil {
			return err
		}
		if token == nil {
			return webauth.NotFound
		}
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		return fn(&apiwrite.Call{Unit: u, R: c.R}, token)
	})
}

func UpdateIntegrationToken(c *webauth.Context) (*webauth.Response, error) {
	in := integrationInput(c, "newToken")
	var errs *apiwrite.Errors
	var uuid string
	opened := false
	err := withIntegration(c, func(call *apiwrite.Call, token *models.IntegrationToken) error {
		opened, uuid = true, token.UUID
		provider := token.Provider
		messages := apiwrite.Messages{"attributes.token": "new token"}
		for key, text := range integrationMessages {
			messages[key] = text
		}
		if errs = in.Validate(messages, integrationRules(provider, true)...); errs.Any() {
			return nil
		}
		return integrationtokens.Change(call, token, integrationOf(in, provider), "ui")
	})
	if err != nil && !opened {
		return nil, err
	}
	c.RenderAs(c.Path("security.integration-tokens"))
	if errs != nil && errs.Any() {
		shown := formErrors(errs)
		for i := range shown {
			if shown[i].Name == "token" {
				shown[i].Name = "newToken"
			}
		}
		return integrationList(c, shown)
	}
	var invalid *webauth.Invalid
	if errors.As(err, &invalid) {
		message := ""
		for _, e := range invalid.Errors {
			if e.Field == "environment_uuids" {
				return integrationList(c, inertia.P("environmentAccess", e.Message))
			}
			if e.Field == "token" {
				message = e.Message
				break
			}
		}
		return integrationList(c, inertia.P("newToken", message))
	}
	if err != nil {
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return integrationList(c, nil)
	}
	c.Flash("integrationTokenSaved", uuid)
	webshell.FlashToast(c, webshell.Toast("success", "Integration token updated successfully."))
	return integrationList(c, nil)
}

func RefreshZones(c *webauth.Context) (*webauth.Response, error) {
	var name string
	var count int64
	opened := false
	err := withIntegration(c, func(call *apiwrite.Call, token *models.IntegrationToken) error {
		opened = true
		name, _ = integrationtokens.Provider(token.Provider)
		if _, err := dns.New(call.Unit).SyncZones(token); err != nil {
			return err
		}
		return call.Tx.QueryRowContext(c, "SELECT count(*) FROM dns_provider_zones WHERE integration_token_id=$1", token.ID).Scan(&count)
	})
	if err != nil && !opened {
		return nil, err
	}
	c.RenderAs(c.Path("security.integration-tokens"))
	if err == nil {
		webshell.FlashToast(c, webshell.Toast("success", fmt.Sprintf("%s zones refreshed. %d accessible zones found.", name, count)))
	} else if err := flashError(c, err); err != nil {
		return nil, err
	}
	return integrationList(c, nil)
}

func DeleteIntegrationToken(c *webauth.Context) (*webauth.Response, error) {
	blocker := ""
	err := withIntegration(c, func(call *apiwrite.Call, token *models.IntegrationToken) (err error) {
		blocker, err = integrationtokens.Remove(call, token, "ui")
		return err
	})
	if err != nil {
		return nil, err
	}
	if blocker != "" {
		return c.JSON(200, inertia.P("deleted", false, "toast", webshell.Toast("error", blocker)))
	}
	return c.JSON(200, inertia.P("deleted", true, "toast", webshell.HtmlToast("success", "Integration token deleted successfully.")))
}
