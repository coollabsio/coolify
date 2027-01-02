package gitsource

import (
	"context"
	"errors"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

// AppInfo asks GitHub who the app is. api is the api_url of the source.
func (c *Client) AppInfo(ctx context.Context, api, token string, header map[string]string, timeout time.Duration) (*outbound.Response, error) {
	rule := c.HTTP.GitSource()
	return c.HTTP.Do(ctx, outbound.Request{Method: http.MethodGet, URL: api + "/app", Token: token, Header: header, Rule: &rule, Redirects: outbound.SameOriginRedirects, Timeout: timeout})
}

// AppSlug is the HTTP part of syncGithubAppName(). It is empty when the answer has no slug.
func (c *Client) AppSlug(ctx context.Context, api, token string) (string, error) {
	response, err := c.AppInfo(ctx, api, token, map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}, 0)
	if err != nil {
		return "", err
	}
	if !response.Successful() {
		if err := GithubClockInSync(response, c.Now()); err != nil {
			return "", err
		}
		return "", errors.New(message(response, "Failed to fetch GitHub App information."))
	}
	return apiwrite.String(field(decode(response), "slug", nil)), nil
}

// AppName is the name of the app for which GitHub accepts the credentials. refused is the message of GitHub, if any.
func (c *Client) AppName(ctx context.Context, g *Github) (name, refused string, err error) {
	token, err := c.GithubJWT(g)
	if err != nil {
		return "", "", err
	}
	response, err := c.AppInfo(ctx, g.APIURL, token, map[string]string{"Accept": "application/vnd.github+json"}, 10*time.Second)
	if err != nil {
		return "", "", err
	}
	if !response.Successful() {
		return "", message(response, "Unknown error"), GithubClockInSync(response, c.Now())
	}
	// The app also needs an installation that gives a token.
	if _, err := c.InstallationToken(ctx, g, 0); err != nil {
		return "", "", err
	}
	body := decode(response)
	if name := field(body, "name", nil); name != nil {
		return apiwrite.String(name), "", nil
	}
	return apiwrite.String(field(body, "slug", "unknown")), "", nil
}

// Username is the account that the OAuth token belongs to. refused is the message of the provider, if any.
func (c *Client) Username(ctx context.Context, s *OAuth) (name, refused string, err error) {
	token, err := c.token(ctx, s, &s.main, "")
	if err != nil {
		return "", "", err
	}
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{Method: http.MethodGet, URL: join(s.APIBase(), "/user"), Token: token,
		Header: map[string]string{"Accept": "application/json"}, Rule: &rule, Redirects: outbound.SameOriginRedirects, Timeout: 10 * time.Second})
	if err != nil {
		return "", "", err
	}
	if !response.Successful() {
		return "", message(response, "Unknown error"), nil
	}
	key := "username"
	if s.Kind == "gitea" {
		key = "login"
	}
	return apiwrite.String(field(decode(response), key, "unknown")), "", nil
}
