package gitsource

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

// ConvertManifest exchanges the code that GitHub sends back for the credentials of the new app. api is the api_url of the
// source. The answer is nil when it is not an object.
func (c *Client) ConvertManifest(ctx context.Context, api, code string) (*apiwrite.Map, error) {
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{Method: http.MethodPost, URL: api + "/app-manifests/" + rawURLEncode(code) + "/conversions",
		Header: map[string]string{"Accept": "application/vnd.github+json", "Content-Type": "application/json"}, Rule: &rule, Redirects: outbound.SameOriginRedirects, Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	if err := response.Err(); err != nil {
		return nil, err
	}
	app, _ := decode(response).(*apiwrite.Map)
	return app, nil
}

// Installation asks GitHub, as the app, for one of its installations.
func (c *Client) Installation(ctx context.Context, g *Github, id string) (*outbound.Response, any, error) {
	token, err := c.GithubJWT(g)
	if err != nil {
		return nil, nil, err
	}
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{Method: http.MethodGet, URL: g.APIURL + "/app/installations/" + id, Token: token,
		Header: map[string]string{"Accept": "application/vnd.github+json"}, Rule: &rule, Redirects: outbound.SameOriginRedirects, Timeout: 10 * time.Second})
	if err != nil {
		return nil, nil, err
	}
	return response, decode(response), nil
}

// Field is data_get() for keys of objects in an answer of a provider. It is nil when a key is missing.
func Field(value any, path string) any { return field(value, path, nil) }

// HasKey tells whether the app has a private key of its own team.
func (g *Github) HasKey() bool { return g.privateKey.Valid }

// Tokens are the credentials that an authorization gives.
type Tokens struct {
	Access, Refresh any
	Lifetime        int64 // Seconds.
}

// Authorize exchanges the code that the provider sends back for tokens. refused is the reason of the provider, if any.
func (c *Client) Authorize(ctx context.Context, s *OAuth, code string) (tokens Tokens, refused string, err error) {
	form := url.Values{"code": {code}, "grant_type": {"authorization_code"}}
	if s.clientID.Valid { // http_build_query() leaves out null.
		form.Set("client_id", s.clientID.String)
	}
	if s.clientSecret.Valid {
		form.Set("client_secret", s.clientSecret.String)
	}
	if s.redirectURI.Valid {
		form.Set("redirect_uri", s.redirectURI.String)
	}
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{Method: http.MethodPost, URL: strings.TrimRight(s.HTMLURL, "/") + providers[s.Kind].path, Form: form, Rule: &rule, Redirects: outbound.SameOriginRedirects})
	if err != nil {
		return tokens, "", err
	}
	body := decode(response)
	if !response.Successful() {
		return tokens, apiwrite.String(field(body, "error_description", "Token exchange failed")), nil
	}
	answer, _ := body.(*apiwrite.Map)
	if answer == nil {
		return tokens, "", errors.New("Trying to access array offset on null")
	}
	// PHP shows these texts, which tell what the answer has not.
	for _, name := range []string{"access_token", "refresh_token"} {
		if !answer.Has(name) {
			return tokens, "", errors.New(`Undefined array key "` + name + `"`)
		}
	}
	tokens = Tokens{answer.Get("access_token"), answer.Get("refresh_token"), lifetimes[s.Kind]}
	if value := answer.Get("expires_in"); value != nil {
		tokens.Lifetime = apiwrite.Int(value)
	}
	return tokens, "", nil
}

// lifetimes are the seconds that a token lasts when the provider does not tell it.
var lifetimes = map[string]int64{"gitlab": 7200, "gitea": 3600}
