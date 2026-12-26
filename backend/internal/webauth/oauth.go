package webauth

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/websession"
)

func (a *App) registerOAuth() {
	a.Handle("auth.redirect", (*Context).startOAuth)
	a.Handle("auth.callback", (*Context).finishOAuth)
}

// Messages of a refused sign-in. Every other reason gives callbackFailed.
const (
	callbackFailed      = "Failed to process callback from login provider."
	oauthRefused        = "Sign-in with this provider failed. Contact your administrator if the problem continues."
	oauthUnverified     = "Your sign-in provider did not verify your email address. Verify it with the provider and try again."
	oauthAlreadyLinked  = "This account already uses another sign-in method. Sign in with that method."
	oauthUsedInvitation = "An invitation created this account, and it is already in use. Sign in with its password, or reset the password with the email link, then sign in with this provider. If email is not set up, ask your administrator."
	registrationClosed  = "Registration is disabled. Please contact the administrator."
)

// oauthError is an exception of the callback. class is the name of the PHP exception for the audit log.
type oauthError struct{ class, reason, message string }

func (e *oauthError) Error() string { return e.reason }

// denied means that the provider answered, but the user may not sign in.
func (e *oauthError) denied() bool { return e.message != callbackFailed }

func refuseOAuth(reason, message string) error {
	return &oauthError{`App\Exceptions\OauthLoginException`, reason, message}
}

func denyOAuth(reason string) error {
	return &oauthError{`Symfony\Component\HttpKernel\Exception\HttpException`, reason, oauthRefused}
}

func brokenOAuth(class, reason string) error { return &oauthError{class, reason, callbackFailed} }

// oauthProvider is a row of oauth_settings that is ready to use.
type oauthProvider struct {
	name, client, secret, redirect, scopes string
	tenant, base                           sql.NullString
	registers, autoJoin                    bool
	verified, pkce                         sql.NullBool
	skew                                   sql.NullInt64
}

// oauthProfile is the user that a provider reports.
type oauthProfile struct {
	id, name, email any
	raw             *apiwrite.Map
	// issuer, subject and verified are set only for OpenID Connect.
	issuer, subject string
	verified        bool
}

func (c *Context) enabledProvider(name string) (*oauthProvider, error) {
	disabled := denyOAuth("OAuth provider is not enabled")
	p := &oauthProvider{name: name}
	var sealed string
	err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(client_id,''),COALESCE(client_secret,''),COALESCE(redirect_uri,''),COALESCE(scopes,''),tenant,base_url,
 COALESCE(allow_registration,false),COALESCE(auto_join_root_team,false),require_email_verified,use_pkce,clock_skew_seconds FROM oauth_settings WHERE provider=$1 AND enabled ORDER BY id LIMIT 1`, name).
		Scan(&p.client, &sealed, &p.redirect, &p.scopes, &p.tenant, &p.base, &p.registers, &p.autoJoin, &p.verified, &p.pkce, &p.skew)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, disabled
	}
	if err != nil {
		return nil, err
	}
	if sealed != "" && sealed != "0" {
		if p.secret, err = cryptreader.String(c.App.Crypt, sealed); err != nil {
			return nil, brokenOAuth(`Illuminate\Contracts\Encryption\DecryptException`, "the client secret cannot be decrypted")
		}
	}
	needed := []string{p.client, p.secret}
	switch name {
	case "azure":
		needed = append(needed, p.tenant.String)
	case "authentik", "clerk", "oidc":
		needed = append(needed, p.base.String)
	}
	if slices.ContainsFunc(needed, func(text string) bool { return !phpvalue.Filled(text) }) {
		return nil, disabled
	}
	if !phpvalue.Filled(p.redirect) {
		settings, err := c.Settings()
		if err != nil {
			return nil, err
		}
		p.redirect = strings.TrimRight(settings.baseURL(), "/") + c.Path("auth.callback", "provider", name)
	}
	return p, nil
}

// endpoints are the addresses of a provider without OpenID Connect discovery, and the scope that Coolify asks for.
type endpoints struct{ authorize, token, user, scope string }

func (p *oauthProvider) endpoints() (endpoints, error) {
	base := p.base.String
	switch p.name {
	case "github":
		return endpoints{"https://github.com/login/oauth/authorize", "https://github.com/login/oauth/access_token", "https://api.github.com/user", "user:email"}, nil
	case "gitlab":
		if base == "" || base == "0" {
			base = "https://gitlab.com"
		}
		base = strings.TrimRight(base, "/")
		return endpoints{base + "/oauth/authorize", base + "/oauth/token", base + "/api/v4/user", "read_user"}, nil
	case "bitbucket":
		return endpoints{"https://bitbucket.org/site/oauth2/authorize", "https://bitbucket.org/site/oauth2/access_token", "https://api.bitbucket.org/2.0/user", "email"}, nil
	case "discord":
		return endpoints{"https://discord.com/api/oauth2/authorize", "https://discord.com/api/oauth2/token", "https://discord.com/api/users/@me", "identify email"}, nil
	case "google":
		return endpoints{"https://accounts.google.com/o/oauth2/auth", "https://oauth2.googleapis.com/token", "https://www.googleapis.com/oauth2/v3/userinfo", "openid profile email"}, nil
	case "infomaniak":
		return endpoints{"https://login.infomaniak.com/authorize", "https://login.infomaniak.com/token", "https://login.infomaniak.com/oauth2/userinfo", "openid email profile"}, nil
	case "azure":
		base = "https://login.microsoftonline.com/" + p.tenant.String
		return endpoints{base + "/oauth2/v2.0/authorize", base + "/oauth2/v2.0/token", "https://graph.microsoft.com/v1.0/me", "User.Read"}, nil
	case "authentik":
		base = strings.TrimRight(base, "/")
		return endpoints{base + "/application/o/authorize/", base + "/application/o/token/", base + "/application/o/userinfo/", "openid goauthentik.io/api profile email"}, nil
	case "clerk":
		return endpoints{base + "/oauth/authorize", base + "/oauth/token", base + "/oauth/userinfo", "email profile"}, nil
	case "zitadel":
		return endpoints{base + "/oauth/v2/authorize", base + "/oauth/v2/token", base + "/oidc/v1/userinfo", "openid profile email"}, nil
	}
	return endpoints{}, brokenOAuth("ErrorException", "unknown OAuth provider")
}

// fields is an ordered form. A null value is not sent, as in http_build_query().
type fields [][2]string

func (f fields) encode() string {
	pairs := make([]string, len(f))
	for i, field := range f {
		pairs[i] = url.QueryEscape(field[0]) + "=" + strings.ReplaceAll(url.QueryEscape(field[1]), "~", "%7E")
	}
	return strings.Join(pairs, "&")
}

func (p *oauthProvider) authorization(scope, state string) fields {
	return fields{{"client_id", p.client}, {"redirect_uri", p.redirect}, {"scope", scope}, {"response_type", "code"}, {"state", state}}
}

func (c *Context) startOAuth() (*Response, error) {
	p, err := c.enabledProvider(c.Params["provider"])
	if e, ok := errors.AsType[*oauthError](err); ok && e.denied() {
		return nil, &Abort{Status: http.StatusForbidden, Message: e.reason}
	}
	if err != nil {
		return nil, err
	}
	state := websession.Random(40)
	c.Session.Put("state", state)
	var target string
	if p.name == "oidc" {
		target, err = c.startOIDC(p, state)
	} else {
		target, err = p.authorizeURL(state)
	}
	if e, ok := errors.AsType[*oauthError](err); ok && !c.expectsJSON() {
		// The error page names what is wrong with the settings of the provider.
		logError("start OAuth sign-in", err)
		return nil, &Abort{Status: http.StatusInternalServerError, Message: e.reason}
	}
	if err != nil {
		return nil, err
	}
	r := respond(http.StatusFound, "text/html; charset=utf-8", []byte("Redirecting\n"))
	r.Header.Set("Location", target)
	return r, nil
}

func (p *oauthProvider) authorizeURL(state string) (string, error) {
	e, err := p.endpoints()
	query := p.authorization(e.scope, state)
	switch {
	case p.name == "discord":
		query = append(query, [2]string{"prompt", "none"})
	case p.name == "google" && p.tenant.Valid:
		query = append(query, [2]string{"hd", p.tenant.String})
	}
	return e.authorize + "?" + query.encode(), err
}

func (c *Context) finishOAuth() (*Response, error) {
	name := c.Params["provider"]
	user, err := c.oauthLogin(name)
	if err != nil {
		return c.refuseOAuthLogin(name, err), nil
	}
	if user.challenges() {
		return c.Redirect(c.Path("two-factor.login")), nil
	}
	return c.Redirect("/"), nil
}

func (c *Context) oauthLogin(name string) (*User, error) {
	p, err := c.enabledProvider(name)
	if err != nil {
		return nil, err
	}
	// The state is used once. It proves that this browser started the sign-in.
	stored := c.Session.String("state")
	switch c.Input["state"].(type) {
	case nil, string:
	default:
		return nil, brokenOAuth("ErrorException", "the state is not a text")
	}
	if stored == "" || stored == "0" || !same(stored, c.Input.String("state")) {
		// The state of the newest attempt stays valid when an older tab returns first.
		return nil, brokenOAuth(`Laravel\Socialite\Two\InvalidStateException`, "the state does not belong to this session")
	}
	c.Session.Forget("state")
	var profile *oauthProfile
	if p.name == "oidc" {
		profile, err = c.oidcProfile(p, stored)
	} else {
		profile, err = c.oauthProfile(p)
	}
	if err != nil {
		return nil, err
	}
	return c.signInWith(p, profile)
}

func (c *Context) refuseOAuthLogin(name string, err error) *Response {
	e, ok := errors.AsType[*oauthError](err)
	if !ok {
		e = &oauthError{"Exception", err.Error(), callbackFailed}
	}
	reason := "callback_error"
	if e.denied() {
		reason = "access_denied"
	}
	if c.firstFailure("audit-failure-dedup", []any{"auth.oauth.callback_failed", c.ClientIP(), reason, nil, nil, nil, "", nil, nil, nil, nil}) {
		c.Audit("auth.oauth.callback_failed", "warning", apiwrite.M("provider", name, "exception_class", e.class, "reason", reason))
	}
	if c.firstFailure("oauth-callback-failure-logged", []any{c.ClientIP(), e.class}) {
		logError("OAuth callback of "+fmt.Sprintf("%q", name), e)
	}
	c.Session.FlashErrors("", websession.FieldError{Field: "0", Message: e.message})
	return c.Redirect(c.Path("login"))
}

// firstFailure tells whether the same failure did not happen in the last minute, in both runtimes. Nothing limits the
// callback requests of a client without a login.
func (c *Context) firstFailure(name string, fingerprint []any) bool {
	raw, err := apiwrite.Encode(fingerprint)
	if err != nil {
		return true
	}
	fresh, err := c.App.Redis.SetNX(c, fmt.Sprintf("%s%s:%x", c.App.CachePrefix, name, sha256.Sum256(raw)), "b:1;", time.Minute).Result()
	return err != nil || fresh
}

// request writes the host as PSR-7 does. An admin can store "HTTPS://Git.Example.com:443".
func (c *Context) request(req outbound.Request) (*outbound.Response, error) {
	if u, err := url.Parse(req.URL); err == nil {
		u.Host = strings.ToLower(u.Host)
		switch u.Scheme {
		case "https":
			u.Host = strings.TrimSuffix(u.Host, ":443")
		case "http":
			u.Host = strings.TrimSuffix(u.Host, ":80")
		}
		req.URL = u.String()
	}
	return c.App.Write.HTTP.Do(c, req)
}

// ask sends a request to a provider and returns the JSON object of the answer. It is empty for other JSON.
func (c *Context) ask(req outbound.Request) (*apiwrite.Map, error) {
	response, err := c.request(req)
	if err != nil {
		return nil, brokenOAuth(`GuzzleHttp\Exception\ConnectException`, err.Error())
	}
	if response.Status >= 400 {
		class := `GuzzleHttp\Exception\ClientException`
		if response.Status >= 500 {
			class = `GuzzleHttp\Exception\ServerException`
		}
		// The body can repeat a secret of the request.
		return nil, brokenOAuth(class, fmt.Sprintf("the provider answered with status %d", response.Status))
	}
	decoded, _ := apiwrite.Decode(response.Body)
	if object, ok := decoded.(*apiwrite.Map); ok {
		return object, nil
	}
	return apiwrite.M(), nil
}

// exchange sends the code of the callback to the token endpoint.
func (c *Context) exchange(p *oauthProvider, endpoint string, extra ...[2]string) (*apiwrite.Map, error) {
	form := fields{{"grant_type", "authorization_code"}, {"client_id", p.client}, {"client_secret", p.secret}}
	if code := c.Input["code"]; code != nil {
		form = append(form, [2]string{"code", c.Input.String("code")})
	}
	form = append(form, [2]string{"redirect_uri", p.redirect})
	req := outbound.Request{Method: "POST", URL: endpoint, Body: []byte(append(form, extra...).encode()),
		Header: map[string]string{"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded"}}
	if p.name == "oidc" {
		req.ConnectTimeout, req.Timeout = 5*time.Second, 10*time.Second
	}
	return c.ask(req)
}

// profileFields are the fields of the user object of each provider. A missing required field is an error.
var profileFields = map[string]struct {
	id, name, email string
	required        []string
}{
	"github":     {"id", "name", "email", []string{"id", "node_id", "login", "avatar_url"}},
	"gitlab":     {"id", "name", "email", []string{"id", "username", "name", "email", "avatar_url"}},
	"bitbucket":  {"uuid", "display_name", "email", []string{"uuid", "username"}},
	"discord":    {"id", "username", "email", []string{"id", "username", "discriminator"}},
	"google":     {"sub", "name", "email", []string{"sub", "name", "email", "picture"}},
	"infomaniak": {"sub", "name", "email", []string{"sub", "name", "email", "picture"}},
	"azure":      {"id", "displayName", "userPrincipalName", []string{"id", "displayName", "userPrincipalName", "mail"}},
	"authentik":  {"sub", "name", "email", []string{"sub"}},
	"clerk":      {"user_id", "name", "email", []string{"user_id", "name", "email"}},
	"zitadel":    {"sub", "name", "email", nil},
}

func (c *Context) oauthProfile(p *oauthProvider) (*oauthProfile, error) {
	e, err := p.endpoints()
	if err != nil {
		return nil, err
	}
	var extra [][2]string
	if p.name == "google" && p.tenant.Valid {
		extra = append(extra, [2]string{"hd", p.tenant.String})
	}
	tokens, err := c.exchange(p, e.token, extra...)
	if err != nil {
		return nil, err
	}
	token := apiwrite.String(tokens.Get("access_token"))
	header := map[string]string{"Authorization": "Bearer " + token}
	req := outbound.Request{Method: "GET", URL: e.user, Header: header}
	switch p.name {
	case "github":
		header["Accept"], header["Authorization"] = "application/vnd.github.v3+json", "token "+token
	case "azure":
		header["Accept"] = "application/json"
	}
	raw, err := c.ask(req)
	if err != nil {
		return nil, err
	}
	if p.name == "github" || p.name == "bitbucket" {
		email, err := c.mainEmail(p.name, req)
		if err != nil {
			return nil, err
		}
		raw.Set("email", email)
	}
	use := profileFields[p.name]
	for _, field := range use.required {
		if !raw.Has(field) {
			return nil, brokenOAuth("ErrorException", "the user of the provider has no "+field)
		}
	}
	return &oauthProfile{id: raw.Get(use.id), name: raw.Get(use.name), email: raw.Get(use.email), raw: raw}, nil
}

// mainEmail reads the verified main address, or nil. A provider that refuses the list gives no address.
func (c *Context) mainEmail(provider string, req outbound.Request) (any, error) {
	req.URL += "/emails"
	response, err := c.request(req)
	if err != nil || response.Status >= 400 {
		return nil, nil
	}
	main, proven, path := "primary", "verified", ""
	if provider == "bitbucket" {
		main, proven, path = "is_primary", "is_confirmed", "values"
	}
	decoded, _ := apiwrite.Decode(response.Body)
	if object, ok := decoded.(*apiwrite.Map); ok && path != "" {
		decoded = object.Get(path)
	}
	list, ok := decoded.([]any)
	if !ok {
		return nil, brokenOAuth("ErrorException", "the provider sent no list of addresses")
	}
	for _, item := range list {
		email, ok := item.(*apiwrite.Map)
		if !ok {
			return nil, brokenOAuth("ErrorException", "the provider sent a wrong list of addresses")
		}
		if (provider != "bitbucket" || email.Get("type") == "email") && apiwrite.Bool(email.Get(main)) && apiwrite.Bool(email.Get(proven)) {
			return email.Get("email"), nil
		}
	}
	return nil, nil
}
