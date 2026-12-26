package credentials

import (
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/integrationtokens"
)

func flagRules(provider string) []apiwrite.FieldRules {
	metadata, automatic, proxied := "sometimes|array", "prohibited", "prohibited"
	if integrationtokens.IsDNSProvider(provider) {
		metadata, automatic = "prohibited", "sometimes|boolean"
	}
	if provider == "cloudflare" {
		proxied = "sometimes|boolean"
	}
	return []apiwrite.FieldRules{apiwrite.F("metadata", metadata), apiwrite.F("automatic_dns", automatic), apiwrite.F("proxied_dns", proxied)}
}

// CreateIntegration is IntegrationTokensController::store().
func CreateIntegration(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	provider, _ := in.Get("provider").(string)
	forDNS := integrationtokens.IsDNSProvider(provider)
	if in.Get("capabilities") == nil {
		in.Set("capabilities", []any{map[bool]string{true: "dns", false: "secrets"}[forDNS]})
	}
	rules := append([]apiwrite.FieldRules{apiwrite.F("provider", "required|in:cloudflare,hetzner,digitalocean,doppler,infisical,vault")}, integrationtokens.TokenRules(provider, "required")...)
	errs := in.Validate(apiwrite.APIMessages(nil), append(rules, flagRules(provider)...)...).
		Extra(in, "provider", "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	token, err := integrationtokens.Store(c, c.P.TeamID, integrationtokens.Token{Provider: provider, Name: in.Text("name"), Secret: in.Text("token"), Capabilities: integrationtokens.CapabilityList(in.Get("capabilities")),
		Metadata: integrationtokens.Settings(provider, integrationtokens.PHPArray(in.Get("metadata"))), Automatic: apiwrite.Bool(inputOr(in, "automatic_dns", true)), Proxied: apiwrite.Bool(in.Get("proxied_dns"))})
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.integration_token.created", apiwrite.M("team_id", c.P.TeamID, "integration_token_uuid", token.UUID(), "provider", provider)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", token.UUID()))
}

func findToken(c *apiwrite.Call) (*apiwrite.Record, error) {
	token, err := c.Load("integration_token", "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if token == nil {
		return nil, apiwrite.NotFound("Integration token")
	}
	return token, c.AuthorizeAdmin("")
}

// UpdateIntegration is IntegrationTokensController::update() with UpdateIntegrationToken.
func UpdateIntegration(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	provider := token.Text("provider")
	metadata := integrationtokens.PHPArray(token.Get("metadata"))
	sent := integrationtokens.PHPArray(in.Get("metadata"))
	for _, key := range sent.Keys() {
		metadata.Set(key, sent.Get(key))
	}
	or := func(key string, fallback any) any {
		if value := in.Get(key); value != nil {
			return value
		}
		return fallback
	}
	merged := apiwrite.Input{Map: apiwrite.M("name", or("name", token.Get("name")), "token", in.Get("token"),
		"capabilities", or("capabilities", token.Get("capabilities")), "metadata", metadata)}
	errs := merged.Validate(apiwrite.APIMessages(nil), integrationtokens.TokenRules(provider, "nullable")...)
	flags := in.Validate(apiwrite.APIMessages(nil), flagRules(provider)...).Extra(in, "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata")
	if errs.Any() || flags.Any() {
		return nil, apiwrite.Invalid(errs.Merge(flags))
	}
	automatic, proxied := integrationtokens.FlagsOf(token)
	change := integrationtokens.Token{Name: merged.Text("name"), Capabilities: integrationtokens.CapabilityList(merged.Get("capabilities")), Metadata: metadata,
		Automatic: apiwrite.Bool(or("automatic_dns", automatic)), Proxied: apiwrite.Bool(or("proxied_dns", proxied))}
	if in.Filled("token") {
		change.Secret = in.Text("token")
	}
	if err := integrationtokens.Change(c, token, change, "api"); err != nil {
		return nil, err
	}
	return tokenData(c, token)
}

// tokenData is the reply without the secret and the provider settings.
func tokenData(c *apiwrite.Call, token *apiwrite.Record) (*apiwrite.Response, error) {
	provider, capabilities := token.Text("provider"), token.Get("capabilities")
	if capabilities == nil {
		capabilities = []any{}
	}
	data := apiwrite.M("uuid", token.UUID(), "name", token.Get("name"), "provider", provider, "capabilities", capabilities)
	if integrationtokens.IsDNSProvider(provider) {
		automatic, proxied := integrationtokens.FlagsOf(token)
		data.Set("automatic_dns", automatic)
		if provider == "cloudflare" {
			data.Set("proxied_dns", proxied)
		}
		var zones int64
		if err := c.Tx.QueryRowContext(c.Ctx, "SELECT count(*) FROM dns_provider_zones WHERE integration_token_id=$1", token.ID()).Scan(&zones); err != nil {
			return nil, err
		}
		data.Set("dns_zones_count", zones)
		data.Set("zones_synced_at", integrationtokens.PHPArray(token.Get("metadata")).Get("zones_synced_at"))
	}
	data.Set("created_at", token.Get("created_at"))
	data.Set("updated_at", token.Get("updated_at"))
	return apiwrite.JSON(200, data)
}

// DeleteIntegration is IntegrationTokensController::destroy().
func DeleteIntegration(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	blocker, err := integrationtokens.Remove(c, token, "api")
	if err != nil {
		return nil, err
	}
	if blocker != "" {
		return apiwrite.Message(409, blocker)
	}
	return apiwrite.Message(200, "Integration token deleted.")
}

// SyncZones is IntegrationTokensController::syncZones().
func SyncZones(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	provider := token.Text("provider")
	if !integrationtokens.IsDNSProvider(provider) {
		return apiwrite.Message(422, "Only DNS provider tokens have DNS zones.")
	}
	count, err := dns.New(c.Unit).SyncZones(token)
	if err != nil {
		return nil, integrationtokens.ProviderError(provider, err)
	}
	return apiwrite.JSON(200, apiwrite.M("zones_count", count))
}

// Neither the integration token nor arbitrary provider metadata may appear in responses.
func (h Handler) Tokens(w http.ResponseWriter, r *http.Request, p access.Principal) {
	uuid := r.PathValue("uuid")
	if !p.Admin {
		if uuid != "" {
			var found bool
			if err := h.DB.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM integration_tokens WHERE team_id=$1 AND uuid=$2)`, p.TeamID, uuid).Scan(&found); err != nil {
				failure(w)
				return
			}
			if !found {
				missing(w, "Integration token")
				return
			}
		}
		h.deny(w, r, p)
		return
	}
	rows, err := h.DB.QueryContext(r.Context(), `
        SELECT jsonb_build_object(
            'uuid', t.uuid, 'name', t.name, 'provider', t.provider, 'capabilities', coalesce(t.capabilities::jsonb,'[]'),
            'created_at', to_char(t.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at', to_char(t.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        ) || CASE WHEN t.provider IN ('cloudflare','hetzner','digitalocean') THEN jsonb_build_object(
            'automatic_dns',(t.metadata::jsonb->'automatic_dns') IS DISTINCT FROM 'false'::jsonb,
            'dns_zones_count',(SELECT count(*) FROM dns_provider_zones z WHERE z.integration_token_id=t.id),
            'zones_synced_at', t.metadata->'zones_synced_at'
        ) ELSE '{}'::jsonb END
          || CASE WHEN t.provider='cloudflare' THEN jsonb_build_object(
            'proxied_dns',(t.metadata::jsonb->'proxied_dns') IS NOT DISTINCT FROM 'true'::jsonb
        ) ELSE '{}'::jsonb END
        FROM integration_tokens t WHERE t.team_id=$1 AND ($2='' OR t.uuid=$2)
        ORDER BY t.created_at DESC,t.id`, p.TeamID, uuid)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item []byte
		if err := rows.Scan(&item); err != nil {
			failure(w)
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	result(w, uuid, "Integration token", items)
}
