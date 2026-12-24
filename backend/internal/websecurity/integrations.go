package websecurity

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"app/internal/apiwrite"
	"app/internal/apiwritecreds"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webform"
)

// settingsFields are the keys of metadata that the forms edit.
var settingsFields = []string{"base_url", "client_id", "namespace", "timeout"}

// CloudflareTemplate is IntegrationToken::cloudflareTokenTemplateUrl().
func CloudflareTemplate(tunnel bool) string {
	permissions, name := `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"}]`, "Coolify DNS Management"
	if tunnel {
		// argotunnel is the key of Cloudflare for the "Cloudflare Tunnel" permission group.
		permissions, name = `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"},{"key":"argotunnel","type":"edit"}]`, "Coolify DNS and Tunnel Management"
	}
	escape := func(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }
	return "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=" + escape(permissions) + "&accountId=%2A&zoneId=all&name=" + escape(name) + "&ref=coolify.io"
}

func integrationProps(c *webauth.Context, u *apiwrite.Unit, token *apiwrite.Record) (inertia.Props, error) {
	rows, err := u.Tx.QueryContext(c, `SELECT id,name,account_name,(SELECT count(*) FROM managed_dns_records r WHERE r.dns_provider_zone_id=z.id)
 FROM dns_provider_zones z WHERE integration_token_id=$1 ORDER BY name`, token.ID())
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
	metadata, settings := object(token.Get("metadata")), inertia.Props{}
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
	capabilities := token.Get("capabilities")
	if capabilities == nil {
		capabilities = []any{}
	}
	name, forDNS := apiwritecreds.IntegrationProvider(token.Text("provider"))
	automatic, proxied := apiwritecreds.IntegrationFlags(token)
	link := func(action string) string {
		return c.Path("security.integration-tokens."+action, "token_uuid", token.UUID())
	}
	return inertia.P("uuid", token.UUID(), "name", token.Get("name"), "provider", token.Get("provider"), "providerName", name, "isDnsProvider", forDNS,
		"capabilities", capabilities, "metadata", settings, "automaticDns", automatic, "proxiedDns", proxied, "dnsZonesCount", len(zones), "zones", zones,
		"zonesSyncedAgo", synced, "canUpdate", c.Team.Admin(), "urls", inertia.P("update", link("update"), "zones", link("zones"), "delete", link("destroy"))), nil
}

func showIntegrations(c *webauth.Context) (*webauth.Response, error) { return integrationList(c, nil) }

func integrationList(c *webauth.Context, errs inertia.Props) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		tokens, err := u.List("integration_token", "created_at DESC", "team_id=$1", c.Team.ID)
		if err != nil {
			return err
		}
		for _, token := range tokens {
			props, err := integrationProps(c, u, token)
			if err != nil {
				return err
			}
			list = append(list, props)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	props := inertia.P("tokens", list, "create", createProps(c, "security.integration-tokens.store"),
		"cloudflareTemplateUrls", inertia.P("dns", CloudflareTemplate(false), "tunnel", CloudflareTemplate(true)))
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
	return apiwrite.Input{Map: apiwrite.M("provider", in.Get("provider"), "name", in.Get("name"), "token", in.Get(secret), "capabilities", in.Get("capabilities"),
		"metadata", metadata, "automaticDns", in.Boolean("automaticDns", false), "proxiedDns", in.Boolean("proxiedDns", false))}
}

func integrationOf(in apiwrite.Input, provider string) apiwritecreds.Integration {
	capabilities := []string{}
	if list, ok := in.Get("capabilities").([]any); ok {
		for _, capability := range list {
			capabilities = append(capabilities, text(capability))
		}
	}
	metadata := apiwrite.M()
	if _, forDNS := apiwritecreds.IntegrationProvider(provider); !forDNS && provider != "doppler" {
		metadata = apiwritecreds.IntegrationSettings(provider, in.Get("metadata").(*apiwrite.Map))
	}
	return apiwritecreds.Integration{Provider: provider, Name: in.Text("name"), Secret: in.Text("token"), Capabilities: capabilities, Metadata: metadata,
		Automatic: in.Get("automaticDns") == true, Proxied: in.Get("proxiedDns") == true}
}

var integrationMessages = apiwrite.Messages{"capabilities.required": "Select at least one capability.", "capabilities.min": "Select at least one capability."}

func storeIntegration(c *webauth.Context) (*webauth.Response, error) {
	return StoreIntegration(c, func(errs inertia.Props) (*webauth.Response, error) {
		c.RenderAs(c.Path("security.integration-tokens"))
		return integrationList(c, errs)
	})
}

// StoreIntegration creates a token from the form of IntegrationTokenCreateForm.svelte. show renders the page of the form.
func StoreIntegration(c *webauth.Context, show func(errs inertia.Props) (*webauth.Response, error)) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	in := integrationInput(c, "token")
	provider := text(in.Get("provider"))
	messages := apiwrite.Messages{"token.regex": "Use a Doppler service token (dp.st.*) or service account token (dp.sa.*)."}
	for key, text := range integrationMessages {
		messages[key] = text
	}
	if errs := in.Validate(messages, apiwritecreds.IntegrationRules(provider, false)...); errs.Any() {
		return show(webform.Errors(errs))
	}
	err := sameTeam(c)
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			token, err := apiwritecreds.StoreIntegration(&apiwrite.Call{Unit: u, R: c.R}, c.Team.ID, integrationOf(in, provider))
			if err != nil {
				return err
			}
			return u.Audit("ui.integration_token.created", apiwrite.M("team_id", c.Team.ID, "integration_token_uuid", token.UUID(),
				"integration_token_name", token.Get("name"), "provider", provider))
		})
	}
	if err != nil {
		if err := flashError(c, err); err != nil {
			return nil, err
		}
		return show(nil)
	}
	c.Flash("integrationTokenAdded", true)
	webform.Toast(c, "success", "Integration token added successfully.")
	return show(nil)
}

func withIntegration(c *webauth.Context, fn func(call *apiwrite.Call, token *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		token, err := find(c, u, "integration_token", c.Params["token_uuid"], "")
		if err != nil {
			return err
		}
		return fn(&apiwrite.Call{Unit: u, R: c.R}, token)
	})
}

func updateIntegration(c *webauth.Context) (*webauth.Response, error) {
	in := integrationInput(c, "newToken")
	var errs *apiwrite.Errors
	var uuid string
	opened := false
	err := withIntegration(c, func(call *apiwrite.Call, token *apiwrite.Record) error {
		opened, uuid = true, token.UUID()
		provider := token.Text("provider")
		messages := apiwrite.Messages{"attributes.token": "new token"}
		for key, text := range integrationMessages {
			messages[key] = text
		}
		if errs = in.Validate(messages, apiwritecreds.IntegrationRules(provider, true)...); errs.Any() {
			return nil
		}
		return apiwritecreds.ChangeIntegration(call, token, integrationOf(in, provider), "ui")
	})
	if err != nil && !opened {
		return nil, err
	}
	c.RenderAs(c.Path("security.integration-tokens"))
	if errs != nil && errs.Any() {
		shown := webform.Errors(errs)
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
	webform.Toast(c, "success", "Integration token updated successfully.")
	return integrationList(c, nil)
}

func refreshZones(c *webauth.Context) (*webauth.Response, error) {
	var name string
	var count int64
	opened := false
	err := withIntegration(c, func(call *apiwrite.Call, token *apiwrite.Record) error {
		opened = true
		name, _ = apiwritecreds.IntegrationProvider(token.Text("provider"))
		if _, err := dns.New(call.Unit).SyncZones(token); err != nil {
			return err
		}
		return call.Tx.QueryRowContext(c, "SELECT count(*) FROM dns_provider_zones WHERE integration_token_id=$1", token.ID()).Scan(&count)
	})
	if err != nil && !opened {
		return nil, err
	}
	c.RenderAs(c.Path("security.integration-tokens"))
	if err == nil {
		webform.Toast(c, "success", fmt.Sprintf("%s zones refreshed. %d accessible zones found.", name, count))
	} else if err := flashError(c, err); err != nil {
		return nil, err
	}
	return integrationList(c, nil)
}

func destroyIntegration(c *webauth.Context) (*webauth.Response, error) {
	blocker := ""
	err := withIntegration(c, func(call *apiwrite.Call, token *apiwrite.Record) (err error) {
		blocker, err = apiwritecreds.RemoveIntegration(call, token, "ui")
		return err
	})
	if err != nil {
		return nil, err
	}
	if blocker != "" {
		return c.JSON(200, inertia.P("deleted", false, "toast", webform.ToastJSON("error", webform.Escape(blocker))))
	}
	return c.JSON(200, inertia.P("deleted", true, "toast", webform.ToastJSON("success", "Integration token deleted successfully.")))
}
