package integrationtokens

import (
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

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
		return ProviderError(provider, err)
	}
	if !accepted {
		return apiwrite.FailMessage(400, tokenErrors[provider])
	}
	return nil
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
