package gitsource

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// OAuth is a gitlab_apps or gitea_apps row.
type OAuth struct {
	Kind         string // "gitlab" or "gitea"
	ID, TeamID   int64
	UUID, Name   string
	APIURL       string
	HTMLURL      string
	Organization string // The allowed owners of a Gitea source.
	PrivateKeyID sql.NullInt64
	Public       bool
	SystemWide   bool

	clientID, clientSecret, redirectURI sql.NullString
	main, clone                         oauthToken
}

type oauthToken struct {
	accessToken, refreshToken sql.NullString
	expiresAt                 sql.NullInt64
}

// Connected is isConnected().
func (s *OAuth) Connected() bool {
	return s.main.accessToken.String != "" && s.main.refreshToken.String != ""
}

// APIBase is apiUrlBase().
func (s *OAuth) APIBase() string {
	version := "/api/v4"
	if s.Kind == "gitea" {
		version = "/api/v1"
	}
	base := strings.TrimRight(s.APIURL, "/")
	if !strings.Contains(base, version) {
		base += version
	}
	return base
}

// AllowsOwner is GiteaApp::allowsRepositoryOwner().
func (s *OAuth) AllowsOwner(owner string) bool {
	empty := true
	for organization := range strings.SplitSeq(s.Organization, ",") {
		if organization = phpvalue.ASCIILower(phpvalue.Trim(organization)); organization == "" || organization == "0" {
			continue
		}
		if organization == phpvalue.ASCIILower(owner) {
			return true
		}
		empty = false
	}
	return empty
}

// Gitlab loads a GitLab source by its id, and Gitea a Gitea or Forgejo source. ErrNotFound tells that it is gone.
func (c *Client) Gitlab(ctx context.Context, id int64) (*OAuth, error) {
	return c.oauth(ctx, "gitlab", id)
}
func (c *Client) Gitea(ctx context.Context, id int64) (*OAuth, error) {
	return c.oauth(ctx, "gitea", id)
}

func (c *Client) oauth(ctx context.Context, kind string, id int64) (*OAuth, error) {
	s := &OAuth{Kind: kind, ID: id}
	var organization sql.NullString
	cloneColumns := sqltext.SQL("NULL,NULL,NULL")
	if kind == "gitlab" {
		cloneColumns = "clone_access_token,clone_refresh_token,clone_expires_at"
	}
	err := c.DB.QueryRowContext(ctx, `SELECT team_id,uuid,name,api_url,html_url,organization,private_key_id,is_public,is_system_wide,
	 access_token,refresh_token,client_id,client_secret,redirect_uri,expires_at,`+cloneColumns+` FROM `+sqltext.Name(kind)+`_apps WHERE id=$1`, id).
		Scan(&s.TeamID, &s.UUID, &s.Name, &s.APIURL, &s.HTMLURL, &organization, &s.PrivateKeyID, &s.Public, &s.SystemWide,
			&s.main.accessToken, &s.main.refreshToken, &s.clientID, &s.clientSecret, &s.redirectURI, &s.main.expiresAt, &s.clone.accessToken, &s.clone.refreshToken, &s.clone.expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoSource
	}
	if err != nil {
		return nil, err
	}
	s.Organization = organization.String
	return s, c.decrypt(&s.main.accessToken, &s.main.refreshToken, &s.clone.accessToken, &s.clone.refreshToken, &s.clientSecret)
}

type provider struct{ label, connect, path, timeout string }

var providers = map[string]provider{
	"gitlab": {"GitLab", "GitLab source has no refresh token. Please reconnect the GitLab app.", "/oauth/token", "GitLab token refresh timed out. Please try again."},
	"gitea":  {"Gitea", "Gitea / Forgejo source has no refresh token. Please reconnect the Gitea / Forgejo App.", "/login/oauth/access_token", "Gitea token refresh timed out. Please try again."},
}

func (c *Client) fresh(token *oauthToken) bool {
	return token.expiresAt.Int64 != 0 && token.expiresAt.Int64 > c.Now().Unix()+60
}

// savedToken never returns an empty token, because a request without a token would then look allowed.
func (token *oauthToken) savedToken() (string, error) {
	if token.accessToken.String == "" {
		return "", errors.New("The git source has no access token.")
	}
	return token.accessToken.String, nil
}

// AccessToken is generateGitlabCloneToken() and generateGiteaCloneToken(): a token
// that is valid for one more minute. The provider accepts a refresh token once, so
// PHP and Go take the same lock before they use it.
func (c *Client) AccessToken(ctx context.Context, s *OAuth) (string, error) {
	if s.Kind == "gitlab" && apiwrite.Filled(s.clone.accessToken.String) && apiwrite.Filled(s.clone.refreshToken.String) {
		return c.token(ctx, s, &s.clone, "clone_")
	}
	return c.token(ctx, s, &s.main, "")
}

func (c *Client) token(ctx context.Context, s *OAuth, token *oauthToken, prefix string) (string, error) {
	p := providers[s.Kind]
	if token.refreshToken.String == "" {
		return "", errors.New(p.connect)
	}
	if c.fresh(token) {
		return token.savedToken()
	}
	key := s.Kind + "_" + prefix + "token_refresh_" + apiwrite.String(s.ID)
	deadline := time.Now().Add(20 * time.Second)
	var release func()
	for {
		unlock, ok, err := c.Locks.Lock(ctx, key, 20*time.Second)
		if err != nil {
			return "", errors.New("cannot lock the token of the git source")
		}
		if ok {
			release = unlock
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if release != nil {
		defer release()
	}
	current, err := c.oauth(ctx, s.Kind, s.ID)
	if err != nil {
		return "", err
	}
	*s = *current
	if c.fresh(token) {
		return token.savedToken()
	}
	if release == nil {
		return "", errors.New(p.timeout)
	}
	return c.refresh(ctx, s, p, token, prefix)
}

func (c *Client) refresh(ctx context.Context, s *OAuth, p provider, token *oauthToken, prefix string) (string, error) {
	form := url.Values{"grant_type": {"refresh_token"}}
	fields := map[string]sql.NullString{"client_id": s.clientID, "client_secret": s.clientSecret, "refresh_token": token.refreshToken}
	if s.Kind == "gitlab" {
		fields["redirect_uri"] = s.redirectURI
	}
	for name, value := range fields {
		if value.Valid { // http_build_query() leaves out null.
			form.Set(name, value.String)
		}
	}
	base := strings.TrimRight(s.HTMLURL, "/")
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{Method: http.MethodPost, URL: base + p.path, Form: form, Rule: &rule, Redirects: outbound.SameOriginRedirects})
	if err != nil {
		return "", err
	}
	body := decode(response)
	if !response.Successful() {
		return "", errors.New("Failed to refresh " + p.label + " token: " + apiwrite.String(field(body, "error_description", string(response.Body))))
	}
	access, _ := field(body, "access_token", nil).(string)
	if access == "" {
		return "", errors.New(p.label + " did not return an access token.")
	}
	next, _ := field(body, "refresh_token", nil).(string)
	if next == "" {
		if s.Kind == "gitlab" {
			return "", errors.New("GitLab did not return a refresh token.")
		}
		next = token.refreshToken.String
	}
	lifetime := lifetimes[s.Kind]
	if value := field(body, "expires_in", nil); value != nil {
		lifetime = apiwrite.Int(value)
	}
	expires := c.Now().Unix() + lifetime
	err = c.Update(ctx, func(u *apiwrite.Unit) error {
		record, err := u.Load(s.Kind+"_app", "id=$1", s.ID)
		if err != nil || record == nil {
			return err
		}
		if err := record.Fill(apiwrite.M(prefix+"access_token", access, prefix+"refresh_token", next, prefix+"expires_at", expires)); err != nil {
			return err
		}
		return u.Save(record)
	})
	if err != nil {
		return "", err
	}
	token.accessToken, token.refreshToken = sql.NullString{String: access, Valid: true}, sql.NullString{String: next, Valid: true}
	token.expiresAt = sql.NullInt64{Int64: expires, Valid: true}
	return access, nil
}

// OAuthGet is Http::GitLab() or Http::Gitea() with ->timeout(20)->retry(3, 200, throw: false)->get().
func (c *Client) OAuthGet(ctx context.Context, s *OAuth, endpoint string, query url.Values) (*outbound.Response, error) {
	return c.oauthDo(ctx, s, http.MethodGet, endpoint, query, nil)
}

func (c *Client) oauthDo(ctx context.Context, s *OAuth, method, endpoint string, query url.Values, data any) (*outbound.Response, error) {
	token, err := c.token(ctx, s, &s.main, "")
	if err != nil {
		return nil, err
	}
	rule := c.HTTP.GitSource()
	return c.HTTP.Do(ctx, outbound.Request{
		Method: method, URL: join(s.APIBase(), endpoint), Query: query, JSON: data, Token: token,
		Header: map[string]string{"Accept": "application/json"}, Rule: &rule, Redirects: outbound.SameOriginRedirects,
		Timeout: 20 * time.Second, Retry: retryShort(nil),
	})
}

// OAuthAPI is gitlabApi() and giteaApi().
func (c *Client) OAuthAPI(ctx context.Context, s *OAuth, endpoint, method string, data any) (any, error) {
	method = strings.ToUpper(method)
	if data == nil && (method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut) {
		data = noFields
	}
	response, err := c.oauthDo(ctx, s, method, endpoint, nil, data)
	if err != nil {
		return nil, err
	}
	if !response.Successful() {
		return nil, errors.New(providers[s.Kind].label + " API call failed: " + message(response, string(response.Body)))
	}
	return decode(response), nil
}
