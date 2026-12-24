package apiwritecreds

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/idtoken"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

var (
	dnsProviders  = []string{"cloudflare", "hetzner", "digitalocean"}
	providerNames = map[string]string{"cloudflare": "Cloudflare", "hetzner": "Hetzner DNS", "digitalocean": "DigitalOcean DNS",
		"doppler": "Doppler", "infisical": "Infisical", "vault": "HashiCorp Vault"}
)

func isDNSProvider(provider string) bool { return slices.Contains(dnsProviders, provider) }

func allowedCapabilities(provider string) string {
	switch {
	case provider == "cloudflare":
		return "dns,tunnel"
	case isDNSProvider(provider):
		return "dns"
	}
	return "secrets"
}

// tokenRules is UpdateIntegrationToken::rules(). A new token also needs a provider and a secret.
func tokenRules(provider, secret string) []apiwrite.FieldRules {
	f := apiwrite.F
	tunnel := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if list := capabilityList(value); slices.Contains(list, "tunnel") && !slices.Contains(list, "dns") {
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

func flagRules(provider string) []apiwrite.FieldRules {
	metadata, automatic, proxied := "sometimes|array", "prohibited", "prohibited"
	if isDNSProvider(provider) {
		metadata, automatic = "prohibited", "sometimes|boolean"
	}
	if provider == "cloudflare" {
		proxied = "sometimes|boolean"
	}
	return []apiwrite.FieldRules{apiwrite.F("metadata", metadata), apiwrite.F("automatic_dns", automatic), apiwrite.F("proxied_dns", proxied)}
}

// capabilityList is array_values(array_unique($capabilities)) for text values.
func capabilityList(value any) []string {
	out := []string{}
	items := phpArray(value)
	for _, key := range items.Keys() {
		if text, ok := items.Get(key).(string); ok && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

func anyList(texts []string) []any {
	out := make([]any, len(texts))
	for i, text := range texts {
		out[i] = text
	}
	return out
}

// phpArray gives a list the keys that it has in PHP. Other values give an empty map.
func phpArray(value any) *apiwrite.Map { return idtoken.Array(value) }

func filledOnly(metadata *apiwrite.Map) *apiwrite.Map {
	out := apiwrite.M()
	for _, key := range metadata.Keys() {
		if value := metadata.Get(key); !apiwrite.Blank(value) {
			out.Set(key, value)
		}
	}
	return out
}

func orNull(metadata *apiwrite.Map) any {
	if metadata.Len() == 0 {
		return nil
	}
	return metadata
}

var tokenErrors = map[string]string{
	"cloudflare":   "The token could not access the selected Cloudflare capabilities. Check its permissions and zone resources.",
	"hetzner":      "The Hetzner token could not list DNS zones. Use an API token with Read & Write permission from the Hetzner Console project that holds the zones.",
	"digitalocean": "The DigitalOcean token could not list domains. Use a personal access token with the domain read, create, update, and delete scopes.",
	"doppler":      "The Doppler token could not be verified. Check the token and its access.",
	"infisical":    "Infisical login failed. Check the base URL, the client ID, and the client secret.",
	"vault":        "The Vault token could not be verified. Check the base URL, the namespace, and the token.",
}

// checkToken is IntegrationTokenValidator::validate(). Its error is the reply of the API.
func checkToken(c *apiwrite.Call, provider, secret string, capabilities []string, metadata *apiwrite.Map) error {
	accepted, err := tokenAccepted(c, provider, secret, capabilities, metadata)
	if err != nil {
		return providerError(provider, err)
	}
	if !accepted {
		return apiwrite.FailMessage(400, tokenErrors[provider])
	}
	return nil
}

// providerError is the reply for a failed request to the provider of a token.
func providerError(provider string, err error) error {
	var connection *outbound.ConnectionError
	var refused *dns.Error
	switch {
	case errors.As(err, &connection):
		return apiwrite.FailMessage(502, "Could not connect to the "+providerNames[provider]+" API. Check the network connection of Coolify and try again.")
	case errors.As(err, &refused):
		return apiwrite.FailMessage(400, refused.Message)
	}
	return err
}

func tokenAccepted(c *apiwrite.Call, provider, secret string, capabilities []string, metadata *apiwrite.Map) (bool, error) {
	switch provider {
	case "cloudflare":
		return cloudflareAccepts(c, secret, capabilities)
	case "hetzner":
		return accepts(c, secret, "https://api.hetzner.cloud/v1/zones?per_page=1")
	case "digitalocean":
		return accepts(c, secret, "https://api.digitalocean.com/v2/domains?per_page=1")
	case "doppler":
		accepted, err := accepts(c, secret, "https://api.doppler.com/v3/me")
		return accepted && err == nil, nil
	case "infisical":
		base, clientID := "https://app.infisical.com", apiwrite.String(metadata.Get("client_id"))
		if metadata.Has("base_url") {
			base = apiwrite.String(metadata.Get("base_url"))
		}
		return selfHostedAccepts(c, base, metadata, outbound.Request{Method: "POST", URL: "/api/v1/auth/universal-auth/login",
			JSON: apiwrite.M("clientId", clientID, "clientSecret", secret)})
	case "vault":
		header := map[string]string{"X-Vault-Token": secret}
		if namespace := metadata.Get("namespace"); !apiwrite.Blank(namespace) {
			header["X-Vault-Namespace"] = apiwrite.String(namespace)
		}
		return selfHostedAccepts(c, apiwrite.String(metadata.Get("base_url")), metadata, outbound.Request{Method: "GET", URL: "/v1/auth/token/lookup-self", Header: header})
	}
	return false, nil
}

func providerGet(c *apiwrite.Call, secret, url string) (*outbound.Response, error) {
	return c.HTTP.Do(c.Ctx, outbound.Request{Method: "GET", URL: url, Token: secret, Header: map[string]string{"Accept": "application/json"}})
}

func accepts(c *apiwrite.Call, secret, url string) (bool, error) {
	response, err := providerGet(c, secret, url)
	return err == nil && response.Successful(), err
}

func cloudflareAccepts(c *apiwrite.Call, secret string, capabilities []string) (bool, error) {
	const api = "https://api.cloudflare.com/client/v4"
	response, err := providerGet(c, secret, api+"/user/tokens/verify")
	if err != nil || !response.Successful() || response.JSON("result.status") != "active" {
		return false, err
	}
	if !slices.Contains(capabilities, "dns") {
		return true, nil
	}
	zones, err := providerGet(c, secret, api+"/zones?per_page=1")
	if err != nil {
		return false, err
	}
	zone, ok := zones.JSON("result.0.id").(string)
	if !ok || !zones.Successful() {
		return false, nil
	}
	accepted, err := accepts(c, secret, api+"/zones/"+zone+"/dns_records?per_page=1")
	if err != nil || !accepted || !slices.Contains(capabilities, "tunnel") {
		return accepted, err
	}
	account, ok := zones.JSON("result.0.account.id").(string)
	if !ok {
		return false, nil
	}
	return accepts(c, secret, api+"/accounts/"+account+"/cfd_tunnel?per_page=1&is_deleted=false")
}

// selfHostedAccepts sends the login of a server that the user chose. A refused
// URL is a ValidationException, and any failed request means a refused token.
func selfHostedAccepts(c *apiwrite.Call, base string, metadata *apiwrite.Map, request outbound.Request) (bool, error) {
	base = strings.TrimRight(base, "/")
	in := apiwrite.Input{Map: apiwrite.M("base_url", base)}
	if errs := in.Validate(nil, apiwrite.F("base_url", c.SafeWebhookURL(outbound.Rule{}))); errs.Any() {
		return false, &invalidURL{errs}
	}
	request.ConnectTimeout, request.Timeout = 5*time.Second, 10*time.Second
	if timeout := metadata.Get("timeout"); !apiwrite.Blank(timeout) {
		request.ConnectTimeout = time.Duration(apiwrite.Int(timeout)) * time.Second
		request.Timeout = request.ConnectTimeout
	}
	if request.Header == nil {
		request.Header = map[string]string{}
	}
	request.Header["Accept"] = "application/json"
	request.URL, request.Rule, request.Redirects, request.MaxBytes = base+request.URL, &outbound.Rule{}, outbound.NoRedirects, 10<<20
	response, err := c.HTTP.Do(c.Ctx, request)
	if err != nil || !response.Successful() {
		return false, nil
	}
	if request.Method == "GET" {
		return true, nil
	}
	access, _ := apiwrite.Decode(response.Body)
	fields, _ := access.(*apiwrite.Map)
	return fields != nil && !apiwrite.Blank(fields.Get("accessToken")), nil
}

// invalidURL is the ValidationException of a refused base URL. Without a
// caller that handles it, the reply is the one of the exception handler.
type invalidURL struct{ errs *apiwrite.Errors }

func (e *invalidURL) Error() string { return "the base URL is refused" }

func (e *invalidURL) Unwrap() error {
	return apiwrite.Fail(422, apiwrite.M("message", e.errs.Summary(), "errors", e.errs))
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
	forDNS := isDNSProvider(provider)
	if in.Get("capabilities") == nil {
		in.Set("capabilities", []any{map[bool]string{true: "dns", false: "secrets"}[forDNS]})
	}
	rules := append([]apiwrite.FieldRules{apiwrite.F("provider", "required|in:cloudflare,hetzner,digitalocean,doppler,infisical,vault")}, tokenRules(provider, "required")...)
	errs := in.Validate(apiwrite.APIMessages(nil), append(rules, flagRules(provider)...)...).
		Extra(in, "provider", "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	token, err := StoreIntegration(c, c.P.TeamID, Integration{Provider: provider, Name: in.Text("name"), Secret: in.Text("token"), Capabilities: capabilityList(in.Get("capabilities")),
		Metadata: IntegrationSettings(provider, phpArray(in.Get("metadata"))), Automatic: apiwrite.Bool(inputOr(in, "automatic_dns", true)), Proxied: apiwrite.Bool(in.Get("proxied_dns"))})
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.integration_token.created", apiwrite.M("team_id", c.P.TeamID, "integration_token_uuid", token.UUID(), "provider", provider)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", token.UUID()))
}

// Integration has the validated fields of an integration token. An empty Secret keeps the saved one.
type Integration struct {
	Provider, Name, Secret string
	Capabilities           []string
	Metadata               *apiwrite.Map
	Automatic, Proxied     bool
}

// IntegrationSettings are the settings in metadata that a provider has a rule for.
func IntegrationSettings(provider string, metadata *apiwrite.Map) *apiwrite.Map {
	switch provider {
	case "infisical":
		return only(apiwrite.Input{Map: metadata}, []string{"base_url", "client_id", "timeout"}).Map
	case "vault":
		return only(apiwrite.Input{Map: metadata}, []string{"base_url", "namespace", "timeout"}).Map
	}
	return metadata
}

// IntegrationRules is CreateIntegrationToken::rules(), and UpdateIntegrationToken::rules() without a provider in the form.
func IntegrationRules(provider string, update bool) []apiwrite.FieldRules {
	if update {
		return tokenRules(provider, "nullable")
	}
	return append([]apiwrite.FieldRules{apiwrite.F("provider", "required|in:cloudflare,hetzner,digitalocean,doppler,infisical,vault")}, tokenRules(provider, "required")...)
}

// IntegrationFlags are automaticDnsEnabled() and proxiedDnsEnabled() of a token.
func IntegrationFlags(token *apiwrite.Record) (automatic, proxied bool) { return tokenFlags(token) }

// IntegrationProvider is $token->providerName(), and whether the provider is a DNS provider.
func IntegrationProvider(provider string) (name string, forDNS bool) {
	return providerNames[provider], isDNSProvider(provider)
}

// StoreIntegration is CreateIntegrationToken::handle().
func StoreIntegration(c *apiwrite.Call, team int64, in Integration) (*apiwrite.Record, error) {
	metadata, forDNS := filledOnly(in.Metadata), isDNSProvider(in.Provider)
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
		return providerError(token.Text("provider"), err)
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

func tokenFlags(token *apiwrite.Record) (automatic, proxied bool) {
	provider, metadata := token.Text("provider"), phpArray(token.Get("metadata"))
	return isDNSProvider(provider) && metadata.Get("automatic_dns") != false, provider == "cloudflare" && metadata.Get("proxied_dns") == true
}

// connectionFields are the settings that decide where or how the secret is sent.
var connectionFields = map[string][]string{"vault": {"base_url", "namespace"}, "infisical": {"base_url", "client_id"}}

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
	metadata := phpArray(token.Get("metadata"))
	sent := phpArray(in.Get("metadata"))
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
	errs := merged.Validate(apiwrite.APIMessages(nil), tokenRules(provider, "nullable")...)
	flags := in.Validate(apiwrite.APIMessages(nil), flagRules(provider)...).Extra(in, "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata")
	if errs.Any() || flags.Any() {
		return nil, apiwrite.Invalid(errs.Merge(flags))
	}
	automatic, proxied := tokenFlags(token)
	change := Integration{Name: merged.Text("name"), Capabilities: capabilityList(merged.Get("capabilities")), Metadata: metadata,
		Automatic: apiwrite.Bool(or("automatic_dns", automatic)), Proxied: apiwrite.Bool(or("proxied_dns", proxied))}
	if in.Filled("token") {
		change.Secret = in.Text("token")
	}
	if err := ChangeIntegration(c, token, change, "api"); err != nil {
		return nil, err
	}
	return tokenData(c, token)
}

// ChangeIntegration is UpdateIntegrationToken::handle(). source is the first part of the audit events.
func ChangeIntegration(c *apiwrite.Call, token *apiwrite.Record, in Integration, source string) error {
	provider := token.Text("provider")
	forDNS := isDNSProvider(provider)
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
	newCapabilities := !slices.Equal(slices.Sorted(slices.Values(capabilities)), slices.Sorted(slices.Values(capabilityList(token.Get("capabilities")))))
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

// looselyEqual is $a == $b for two arrays of provider settings.
func looselyEqual(a, b *apiwrite.Map) bool {
	if a.Len() != b.Len() {
		return false
	}
	for _, key := range a.Keys() {
		x, y := a.Get(key), b.Get(key)
		_, boolX := x.(bool)
		_, boolY := y.(bool)
		switch {
		case !b.Has(key):
			return false
		case boolX || boolY:
			if apiwrite.Bool(x) != apiwrite.Bool(y) {
				return false
			}
		case isArray(x) != isArray(y):
			return false
		case isArray(x):
			if !looselyEqual(phpArray(x), phpArray(y)) {
				return false
			}
		case phpvalue.Compare(apiwrite.String(x), apiwrite.String(y)) != 0:
			return false
		}
	}
	return true
}

func isArray(value any) bool {
	switch value.(type) {
	case *apiwrite.Map, []any:
		return true
	}
	return false
}

// auditURL is auditUrl(): the URL without user info, query and fragment.
func auditURL(value any) any {
	text, _ := value.(string)
	if text == "" {
		return nil
	}
	parts, ok := phpvalue.ParseURL(text)
	if !ok || parts.Scheme == "" || parts.Host == "" {
		return "[invalid-url]"
	}
	out := parts.Scheme + "://" + parts.Host
	if parts.HasPort {
		out += ":" + strconv.Itoa(parts.Port)
	}
	return out + parts.Path
}

// tokenData is the reply without the secret and the provider settings.
func tokenData(c *apiwrite.Call, token *apiwrite.Record) (*apiwrite.Response, error) {
	provider, capabilities := token.Text("provider"), token.Get("capabilities")
	if capabilities == nil {
		capabilities = []any{}
	}
	data := apiwrite.M("uuid", token.UUID(), "name", token.Get("name"), "provider", provider, "capabilities", capabilities)
	if isDNSProvider(provider) {
		automatic, proxied := tokenFlags(token)
		data.Set("automatic_dns", automatic)
		if provider == "cloudflare" {
			data.Set("proxied_dns", proxied)
		}
		var zones int64
		if err := c.Tx.QueryRowContext(c.Ctx, "SELECT count(*) FROM dns_provider_zones WHERE integration_token_id=$1", token.ID()).Scan(&zones); err != nil {
			return nil, err
		}
		data.Set("dns_zones_count", zones)
		data.Set("zones_synced_at", phpArray(token.Get("metadata")).Get("zones_synced_at"))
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
	blocker, err := RemoveIntegration(c, token, "api")
	if err != nil {
		return nil, err
	}
	if blocker != "" {
		return apiwrite.Message(409, blocker)
	}
	return apiwrite.Message(200, "Integration token deleted.")
}

// RemoveIntegration is DeleteIntegrationToken::handle(). It returns why the token was not deleted.
func RemoveIntegration(c *apiwrite.Call, token *apiwrite.Record, source string) (blocker string, err error) {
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

// SyncZones is IntegrationTokensController::syncZones().
func SyncZones(c *apiwrite.Call) (*apiwrite.Response, error) {
	token, err := findToken(c)
	if err != nil {
		return nil, err
	}
	provider := token.Text("provider")
	if !isDNSProvider(provider) {
		return apiwrite.Message(422, "Only DNS provider tokens have DNS zones.")
	}
	count, err := dns.New(c.Unit).SyncZones(token)
	if err != nil {
		return nil, providerError(provider, err)
	}
	return apiwrite.JSON(200, apiwrite.M("zones_count", count))
}
