package secretmanager

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/models"
)

// Source is a secret_manager_links row of a resource with its token.
type Source struct {
	Link  *models.SecretManagerLink
	Token *models.IntegrationToken
	unit  *apiwrite.Unit
	team  int64
}

// Find gives the named source of a resource, or nil. team is the team of the resource.
func Find(u *apiwrite.Unit, resource *apiwrite.Record, team int64, name string) (*Source, error) {
	links, err := models.List[models.SecretManagerLink](u.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND name=$3", resource.Model.Class, resource.ID(), name)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	tokens, err := models.List[models.IntegrationToken](u.Ctx, "id", "id=$1", links[0].IntegrationTokenID)
	if err != nil || len(tokens) == 0 {
		return nil, err
	}
	return &Source{Link: links[0], Token: tokens[0], unit: u, team: team}, nil
}

// Name is the source name in references.
func (s *Source) Name() string { return s.Link.Name }

// Fetch reads all secrets of the source. It commits first, because the provider
// can take long. settingsURL is the page that the message about a refused
// internal address names.
func (s *Source) Fetch(settingsURL string) (map[string]string, error) {
	if s.Token.TeamID != s.team {
		return nil, errors.New("The secret manager token does not belong to the team of this resource.")
	}
	provider := s.Token.Provider
	switch provider {
	case "doppler", "infisical", "vault":
	default:
		return nil, errors.New("Unsupported secret manager provider [" + provider + "].")
	}
	if err := s.unit.Commit(); err != nil {
		return nil, err
	}
	switch provider {
	case "doppler":
		return s.doppler()
	case "infisical":
		return s.infisical(settingsURL)
	}
	return s.vault(settingsURL)
}

func get(fields any, key, fallback string) string {
	m, _ := fields.(*phpvalue.Map)
	if !m.Has(key) {
		return fallback
	}
	return apiwrite.String(m.Get(key))
}

func (s *Source) setting(key, fallback string) string {
	return get(s.Link.Settings.Decode(), key, fallback)
}
func (s *Source) option(key, fallback string) string {
	return get(s.Token.Metadata.Decode(), key, fallback)
}

func (s *Source) doppler() (map[string]string, error) {
	query := url.Values{"format": {"json"}}
	for _, key := range []string{"project", "config"} {
		if value := s.setting(key, ""); phpvalue.Filled(value) {
			query.Set(key, value)
		}
	}
	response, err := s.unit.HTTP.Do(s.unit.Ctx, outbound.Request{Method: "GET", URL: "https://api.doppler.com/v3/configs/config/secrets/download",
		Query: query, Token: s.Token.Token.Text(s.unit.Crypt), Header: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		return nil, refused("Doppler API error: ", response, "messages.0")
	}
	return values(php.DecodeJSON(string(response.Body))), nil
}

// refused is the message of the provider, or the status without one.
func refused(prefix string, response *outbound.Response, path string) error {
	if message := response.JSON(path); message != nil {
		return errors.New(prefix + response.String(path, "Array"))
	}
	return errors.New(prefix + "HTTP " + php.String(response.Status))
}

func values(document any) map[string]string {
	out := map[string]string{}
	secrets, _ := document.(*php.Array)
	for _, key := range secrets.Keys() {
		value, ok := secrets.Get(key).(string)
		if !ok {
			value = php.EncodeJSON(secrets.Get(key))
		}
		out[php.String(key)] = value
	}
	return out
}

// selfHosted sends requests to a server that the user chose.
type selfHosted struct {
	source  *Source
	base    string
	timeout time.Duration
}

func (s *Source) selfHosted(base, settingsURL string) (*selfHosted, error) {
	base = strings.TrimRight(base, "/")
	if message := s.unit.HTTP.Validate(s.unit.Ctx, outbound.Rule{}, "base url", base, settingsURL); message != "" {
		// PHP puts the raw attribute name in only this message.
		return nil, errors.New(strings.Replace(message, "The base url points to a local or private address", "The base_url points to a local or private address", 1))
	}
	h := &selfHosted{source: s, base: base}
	if timeout := s.option("timeout", ""); phpvalue.Filled(timeout) {
		h.timeout = time.Duration(apiwrite.Int(timeout)) * time.Second
	}
	return h, nil
}

func (h *selfHosted) do(request outbound.Request) (*outbound.Response, error) {
	request.URL = h.base + request.URL
	request.ConnectTimeout, request.Timeout = 5*time.Second, 10*time.Second
	if h.timeout > 0 {
		request.ConnectTimeout, request.Timeout = h.timeout, h.timeout
	}
	if request.Header == nil {
		request.Header = map[string]string{}
	}
	request.Header["Accept"] = "application/json"
	request.Rule, request.Redirects, request.MaxBytes = &outbound.Rule{}, outbound.NoRedirects, 10<<20
	return h.source.unit.HTTP.Do(h.source.unit.Ctx, request)
}

func (s *Source) infisical(settingsURL string) (map[string]string, error) {
	server, err := s.selfHosted(s.option("base_url", "https://app.infisical.com"), settingsURL)
	if err != nil {
		return nil, err
	}
	login, err := server.do(outbound.Request{Method: "POST", URL: "/api/v1/auth/universal-auth/login",
		JSON: apiwrite.M("clientId", s.option("client_id", ""), "clientSecret", s.Token.Token.Text(s.unit.Crypt))})
	if err != nil {
		return nil, err
	}
	token := login.String("accessToken", "")
	if !login.Successful() || !phpvalue.Filled(token) {
		return nil, refused("Infisical login failed: ", login, "message")
	}
	path := s.setting("secret_path", "/")
	if path == "" || path == "0" {
		path = "/"
	}
	project := s.setting("project_id", "")
	query := url.Values{"projectId": {project}, "environment": {s.setting("environment", "")}, "secretPath": {path}, "includeImports": {"true"},
		"expandSecretReferences": {"true"}, "viewSecretValue": {"true"}}
	response, err := server.do(outbound.Request{Method: "GET", URL: "/api/v4/secrets", Query: query, Token: token})
	if err != nil {
		return nil, err
	}
	if response.Status == 404 {
		// Older servers have only this route.
		query.Del("projectId")
		query.Del("includeImports")
		query.Set("workspaceId", project)
		query.Set("include_imports", "true")
		if response, err = server.do(outbound.Request{Method: "GET", URL: "/api/v3/secrets/raw", Query: query, Token: token}); err != nil {
			return nil, err
		}
	}
	if !response.Successful() {
		return nil, refused("Infisical API error: ", response, "message")
	}
	document, _ := php.DecodeJSON(string(response.Body)).(*php.Array)
	// A later import replaces an earlier one, and the secrets of the folder replace all imports.
	out := map[string]string{}
	for _, folder := range append(document.Array("imports").Values(), document) {
		folder, _ := folder.(*php.Array)
		for _, item := range folder.Array("secrets").Values() {
			secret, _ := item.(*php.Array)
			out[php.String(secret.Get("secretKey"))] = php.String(secret.Get("secretValue"))
		}
	}
	return out, nil
}

var notInPath = regexp.MustCompile(`[^A-Za-z0-9_\-.~!$&'()*+,;=%:@/?#]+|%(?:[^0-9A-Fa-f]|[0-9A-Fa-f][^0-9A-Fa-f]|.?$)`)

// encodePath escapes the characters that a URL cannot have, as Guzzle does. An
// escape sequence stays as it is.
func encodePath(path string) string {
	return notInPath.ReplaceAllStringFunc(path, func(text string) string {
		if text[0] == '%' {
			return "%25" + encodePath(text[1:])
		}
		return url.PathEscape(text)
	})
}

func (s *Source) vault(settingsURL string) (map[string]string, error) {
	server, err := s.selfHosted(s.option("base_url", ""), settingsURL)
	if err != nil {
		return nil, err
	}
	header := map[string]string{"X-Vault-Token": s.Token.Token.Text(s.unit.Crypt)}
	if namespace := s.option("namespace", ""); phpvalue.Filled(namespace) {
		header["X-Vault-Namespace"] = namespace
	}
	response, err := server.do(outbound.Request{Method: "GET", Header: header,
		URL: "/v1/" + encodePath(strings.Trim(s.setting("mount", "secret"), "/")+"/data/"+strings.Trim(s.setting("path", ""), "/"))})
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		return nil, refused("Vault API error: ", response, "errors.0")
	}
	document, _ := php.DecodeJSON(string(response.Body)).(*php.Array)
	return values(document.Array("data").Get("data")), nil
}

// Keys gives the names of the secrets in the order of PHP's sort().
func Keys(secrets map[string]string) []string {
	keys := make([]string, 0, len(secrets))
	for key := range secrets {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	slices.SortStableFunc(keys, phpvalue.Compare)
	return keys
}
