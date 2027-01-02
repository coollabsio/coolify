package credentials

import (
	"encoding/json"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/idtoken"
	"app/internal/integrationtokens"
	"app/models"
)

func flagRules(provider string) []apiwrite.FieldRules {
	access := "sometimes|nullable|array|list"
	metadata, automatic, proxied := "sometimes|array", "prohibited", "prohibited"
	if integrationtokens.IsDNSProvider(provider) {
		access = "missing"
		metadata, automatic = "prohibited", "sometimes|boolean"
	}
	if provider == "cloudflare" {
		proxied = "sometimes|boolean"
	}
	return []apiwrite.FieldRules{apiwrite.F("environment_uuids", access), apiwrite.F("environment_uuids.*", "string|distinct"), apiwrite.F("metadata", metadata), apiwrite.F("automatic_dns", automatic), apiwrite.F("proxied_dns", proxied)}
}

func tokenAccess(in apiwrite.Input) *integrationtokens.Access {
	if !in.Has("environment_uuids") {
		return nil
	}
	return &integrationtokens.Access{Selected: integrationtokens.UUIDs(in.Get("environment_uuids"))}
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
		Extra(in, "provider", "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata", "environment_uuids")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	token, err := integrationtokens.Store(c, c.P.TeamID, integrationtokens.Token{Access: tokenAccess(in), Provider: provider, Name: in.Text("name"), Secret: in.Text("token"), Capabilities: integrationtokens.CapabilityList(in.Get("capabilities")),
		Metadata: integrationtokens.Settings(provider, idtoken.Array(in.Get("metadata"))), Automatic: apiwrite.Bool(inputOr(in, "automatic_dns", true)), Proxied: apiwrite.Bool(in.Get("proxied_dns"))})
	if err != nil {
		return nil, err
	}
	audit := apiwrite.M("team_id", c.P.TeamID, "integration_token_uuid", token.UUID, "provider", provider)
	if integrationtokens.IsSecretManager(provider) {
		audit.Set("environment_uuids", integrationtokens.AuditAccess(integrationtokens.UUIDs(in.Get("environment_uuids"))))
	}
	if err := c.Audit("api.integration_token.created", audit); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", token.UUID))
}

func findToken(c *apiwrite.Call) (*models.IntegrationToken, error) {
	token, err := models.LoadOwned[models.IntegrationToken](c.Ctx, c.P.TeamID, "uuid=$2", c.Param("uuid"))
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
	provider := token.Provider
	metadata := idtoken.Array(token.Metadata.Decode())
	sent := idtoken.Array(in.Get("metadata"))
	for _, key := range sent.Keys() {
		metadata.Set(key, sent.Get(key))
	}
	or := func(key string, fallback any) any {
		if value := in.Get(key); value != nil {
			return value
		}
		return fallback
	}
	merged := apiwrite.Input{Map: apiwrite.M("name", or("name", token.Name), "token", in.Get("token"),
		"capabilities", or("capabilities", token.Capabilities.Decode()), "metadata", metadata)}
	errs := merged.Validate(apiwrite.APIMessages(nil), integrationtokens.TokenRules(provider, "nullable")...)
	flags := in.Validate(apiwrite.APIMessages(nil), flagRules(provider)...).Extra(in, "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata", "environment_uuids")
	if errs.Any() || flags.Any() {
		return nil, apiwrite.Invalid(errs.Merge(flags))
	}
	automatic, proxied := integrationtokens.Flags(token)
	change := integrationtokens.Token{Access: tokenAccess(in), Name: merged.Text("name"), Capabilities: integrationtokens.CapabilityList(merged.Get("capabilities")), Metadata: metadata,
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
func tokenData(c *apiwrite.Call, token *models.IntegrationToken) (*apiwrite.Response, error) {
	provider, capabilities := token.Provider, token.Capabilities.Decode()
	if capabilities == nil {
		capabilities = []any{}
	}
	data := apiwrite.M("uuid", token.UUID, "name", token.Name, "provider", provider, "capabilities", capabilities)
	if integrationtokens.IsDNSProvider(provider) {
		automatic, proxied := integrationtokens.Flags(token)
		data.Set("automatic_dns", automatic)
		if provider == "cloudflare" {
			data.Set("proxied_dns", proxied)
		}
		zones, err := models.Count[models.DnsProviderZone](c.Ctx, "integration_token_id=$1", token.ID)
		if err != nil {
			return nil, err
		}
		data.Set("dns_zones_count", zones)
		data.Set("zones_synced_at", idtoken.Array(token.Metadata.Decode()).Get("zones_synced_at"))
	}
	if integrationtokens.IsSecretManager(provider) {
		access, err := integrationtokens.EnvironmentAccess(c.Ctx, token)
		if err != nil {
			return nil, err
		}
		data.Set("environment_uuids", access)
	}
	data.Set("created_at", models.JSONTime(token.CreatedAt))
	data.Set("updated_at", models.JSONTime(token.UpdatedAt))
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
	provider := token.Provider
	if !integrationtokens.IsDNSProvider(provider) {
		return apiwrite.Message(422, "Only DNS provider tokens have DNS zones.")
	}
	count, err := dns.New(c.Unit).SyncZones(token)
	if err != nil {
		return nil, integrationtokens.ProviderError(provider, err)
	}
	return apiwrite.JSON(200, apiwrite.M("zones_count", count))
}

func ListIntegrations(c *api.Context) {
	if !c.P.Admin {
		c.Deny()
		return
	}
	items, err := integrations(c, "")
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, items)
}

func ShowIntegration(c *api.Context) {
	uuid := c.R.PathValue("uuid")
	if !c.P.Admin {
		found, err := models.ExistsOwned[models.IntegrationToken](c.ModelContext(), c.P.TeamID, "uuid=$2", uuid)
		if err != nil {
			apipage.Failed(c.W)
			return
		}
		if !found {
			apipage.Message(c.W, 404, "Integration token not found.")
			return
		}
		c.Deny()
		return
	}
	items, err := integrations(c, uuid)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	replyFirst(c.W, "Integration token", items)
}

// integrations reads the integration tokens of the team, or the one with the uuid.
// Neither the integration token nor arbitrary provider metadata may appear in responses.
func integrations(c *api.Context, uuid string) ([]json.RawMessage, error) {
	rows, err := c.DB.QueryContext(c.R.Context(), `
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
          || CASE WHEN t.provider IN ('doppler','infisical','vault') THEN jsonb_build_object(
            'environment_uuids', CASE WHEN t.restrict_to_environments THEN coalesce((
                SELECT jsonb_agg(e.uuid ORDER BY e.uuid) FROM environment_integration_token g
                JOIN environments e ON e.id=g.environment_id JOIN projects p ON p.id=e.project_id
                WHERE g.integration_token_id=t.id AND p.team_id=t.team_id
            ),'[]'::jsonb) END
        ) ELSE '{}'::jsonb END
        FROM integration_tokens t WHERE t.team_id=$1 AND ($2='' OR t.uuid=$2)
        ORDER BY t.created_at DESC,t.id`, c.P.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item []byte
		if err := rows.Scan(&item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
