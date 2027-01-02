package gitsource

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

// Github is a github_apps row. It keeps its installation token, so one job or
// request does not ask GitHub for a new token before each call.
type Github struct {
	ID, TeamID             int64
	UUID, Name             string
	APIURL, HTMLURL        string
	Organization           string
	AppID, InstallationID  sql.NullInt64
	PrivateKeyID           sql.NullInt64
	Public, SystemWide     bool
	Deployments            string
	privateKey             sql.NullString
	apiToken, cloneToken   keptToken
	clientID, clientSecret sql.NullString
}

// keptToken is an installation token in memory.
type keptToken struct {
	value   string
	expires time.Time
}

// Connected is GithubApp::isConnected().
func (g *Github) Connected() bool { return g.Public || g.AppID.Valid && g.InstallationID.Valid }

// Github loads a source by its id. ErrNotFound tells that it is gone.
func (c *Client) Github(ctx context.Context, id int64) (*Github, error) {
	g := &Github{ID: id}
	var organization, deployments sql.NullString
	// githubAppPrivateKey(): the key must belong to the team of the app.
	err := c.DB.QueryRowContext(ctx, `SELECT g.team_id,g.uuid,g.name,g.api_url,g.html_url,g.organization,g.app_id,g.installation_id,
	 g.private_key_id,g.is_public,g.is_system_wide,g.deployments,g.client_id,g.client_secret,k.private_key FROM github_apps g
	 LEFT JOIN private_keys k ON k.id=g.private_key_id AND k.team_id=g.team_id WHERE g.id=$1`, id).
		Scan(&g.TeamID, &g.UUID, &g.Name, &g.APIURL, &g.HTMLURL, &organization, &g.AppID, &g.InstallationID,
			&g.PrivateKeyID, &g.Public, &g.SystemWide, &deployments, &g.clientID, &g.clientSecret, &g.privateKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoSource
	}
	g.Organization, g.Deployments = organization.String, deployments.String
	return g, err
}

// GithubJWT is generateGithubToken($source, 'jwt').
func (c *Client) GithubJWT(g *Github) (string, error) {
	if !g.privateKey.Valid {
		return "", &AppError{http.StatusUnprocessableEntity, "Private key not found for this GitHub App."}
	}
	key := g.privateKey
	if err := c.decrypt(&key); err != nil {
		return "", err
	}
	issuer := ""
	if g.AppID.Valid {
		issuer = strconv.FormatInt(g.AppID.Int64, 10)
	}
	return SignGithubJWT(key.String, issuer, c.Now())
}

// SignGithubJWT is generateGithubAppJwt(). RS256 has no randomness, so PHP makes the same token.
func SignGithubJWT(pemKey, appID string, now time.Time) (string, error) {
	key, err := rsaKey(pemKey)
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode([]byte(`{"typ":"JWT","alg":"RS256"}`)) + "." +
		encode(fmt.Appendf(nil, `{"iss":%q,"iat":%d,"exp":%d}`, appID, now.Unix()-60, now.Unix()+480))
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", &AppError{http.StatusUnprocessableEntity, "The private key of this GitHub App cannot sign."}
	}
	return signed + "." + encode(signature), nil
}

func rsaKey(pemKey string) (*rsa.PrivateKey, error) {
	invalid := &AppError{http.StatusUnprocessableEntity, "The private key of this GitHub App is not valid."}
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return nil, invalid
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, invalid
	}
	return key, nil
}

// AppError tells why Coolify cannot use a GitHub App. Status is the answer of the API: 422 for the settings of the app, and
// 502 when GitHub gives no token. It is GithubAppException.
type AppError struct {
	Status  int
	Message string
}

func (e *AppError) Error() string { return e.Message }

// AppFailure is GithubController::githubFailure(): the answer for a GitHub App that Coolify cannot use, or for a GitHub that does
// not answer. ok is false for another error.
func AppFailure(err error) (status int, message string, ok bool) {
	if app, ok := errors.AsType[*AppError](err); ok {
		return app.Status, app.Message, true
	}
	if clock, ok := errors.AsType[*ClockError](err); ok {
		return http.StatusBadGateway, strings.ReplaceAll(clock.Message, "<br>", " "), true
	}
	_, lost := errors.AsType[*outbound.ConnectionError](err)
	_, refused := errors.AsType[outbound.RefusedURL](err)
	return http.StatusBadGateway, "Could not connect to the GitHub API. Check the API URL of the GitHub App and the network connection of Coolify.", lost || refused
}

// ClockError tells that the clocks of Coolify and GitHub differ. PHP throws a plain Exception for it, so code that
// catches a RuntimeException does not see it.
type ClockError struct{ Message string }

func (e *ClockError) Error() string { return e.Message }

// GithubClockInSync is assertGithubClockInSync(). Call it with the failed reply to a JWT request.
func GithubClockInSync(response *outbound.Response, now time.Time) error {
	github, err := http.ParseTime(response.Header.Get("Date"))
	if err != nil {
		return nil
	}
	difference := math.Abs(github.Sub(now).Seconds())
	if difference <= 50 {
		return nil
	}
	return &ClockError{fmt.Sprintf("System time is out of sync with GitHub API time:<br>- System time: %s UTC<br>- GitHub time: %s UTC<br>- Difference: %s seconds<br>Please synchronize your system clock.",
		now.UTC().Format(time.DateTime), github.UTC().Format(time.DateTime), strconv.FormatFloat(difference, 'f', -1, 64))}
}

// transient is isTransientGithubFailure().
func transient(err error) bool {
	if _, ok := errors.AsType[*outbound.ConnectionError](err); ok {
		return true
	}
	status, ok := errors.AsType[*outbound.StatusError](err)
	return ok && status.Response.Status >= 500
}

// retryGithub is ->retry(3, fn ($attempt) => $attempt * 1000, isTransientGithubFailure(...), throw: false).
func retryGithub() outbound.Retry {
	return outbound.Retry{Times: 3, Delay: outbound.Backoff(time.Second), When: transient}
}

// noFields is the body of ->post($url) in Laravel.
var noFields = []any{}

// InstallationToken is GithubApp::installationToken(). The token gives access to
// every repository of the installation with every permission of the App, so never
// show or log it, and never send it to a server. A timeout of 0 keeps the default
// of the HTTP client.
func (c *Client) InstallationToken(ctx context.Context, g *Github, timeout time.Duration) (string, error) {
	return c.installationToken(ctx, g, timeout, &g.apiToken, noFields)
}

// CloneToken is generateGithubCloneToken(): the token that git uses on a server. It can only read repository contents,
// because everyone with root on that server can read it. Submodules can be in other repositories, so it is not limited
// to one repository.
func (c *Client) CloneToken(ctx context.Context, g *Github) (string, error) {
	return c.installationToken(ctx, g, 0, &g.cloneToken, apiwrite.M("permissions", apiwrite.M("contents", "read")))
}

func (c *Client) installationToken(ctx context.Context, g *Github, timeout time.Duration, kept *keptToken, body any) (string, error) {
	if kept.value != "" && c.Now().Before(kept.expires) {
		return kept.value, nil
	}
	jwt, err := c.GithubJWT(g)
	if err != nil {
		return "", err
	}
	installation := ""
	if g.InstallationID.Valid {
		installation = strconv.FormatInt(g.InstallationID.Int64, 10)
	}
	rule := c.HTTP.GitSource()
	response, err := c.HTTP.Do(ctx, outbound.Request{
		Method: http.MethodPost, URL: g.APIURL + "/app/installations/" + installation + "/access_tokens", Token: jwt,
		Header: map[string]string{"Accept": "application/vnd.github.machine-man-preview+json"},
		JSON:   body, Rule: &rule, Redirects: outbound.SameOriginRedirects, Timeout: timeout, ConnectTimeout: timeout, Retry: retryGithub(),
	})
	if err != nil {
		return "", err
	}
	if !response.Successful() {
		if err := GithubClockInSync(response, c.Now()); err != nil {
			return "", err
		}
		text := message(response, fmt.Sprintf("HTTP %d", response.Status))
		if text == "Not Found" {
			text = "GitHub App installation " + installation + " was not found. Install the GitHub App again or update its installation ID."
		}
		return "", &AppError{http.StatusBadGateway, "Failed to get installation token for " + g.Name + " with error: " + text}
	}
	token, _ := field(decode(response), "token", nil).(string)
	if token == "" {
		return "", &AppError{http.StatusBadGateway, "GitHub did not return an installation token."}
	}
	*kept = keptToken{token, c.Now().Add(50 * time.Minute)}
	return token, nil
}

// GithubRequest changes a call of GithubDo.
type GithubRequest struct {
	Method                  string // GET when empty.
	Query                   url.Values
	JSON                    any
	Timeout, ConnectTimeout time.Duration
	Retry                   outbound.Retry
	anonymous               bool
}

// GithubDo is Http::GitHub($source->api_url, generateGithubInstallationToken($source)).
func (c *Client) GithubDo(ctx context.Context, g *Github, endpoint string, req GithubRequest) (*outbound.Response, error) {
	header := map[string]string{"Accept": "application/vnd.github.v3+json"}
	token := ""
	if !req.anonymous {
		var err error
		if token, err = c.InstallationToken(ctx, g, req.ConnectTimeout); err != nil {
			return nil, err
		}
		header["X-GitHub-Api-Version"] = "2022-11-28"
	}
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	rule := c.HTTP.GitSource()
	return c.HTTP.Do(ctx, outbound.Request{
		Method: req.Method, URL: join(g.APIURL, endpoint), Query: req.Query, JSON: req.JSON, Token: token, Header: header, Rule: &rule,
		Redirects: outbound.SameOriginRedirects, Timeout: req.Timeout, ConnectTimeout: req.ConnectTimeout, Retry: req.Retry,
	})
}

// GithubRetryShort is ->retry(3, 200, throw: false) of the GitHub API routes.
func GithubRetryShort() outbound.Retry { return retryShort(nil) }

// GithubAPI is githubApi(). It returns the decoded body and the reply. The error
// of a failed reply is an *Error with its status, unless throwError is false.
func (c *Client) GithubAPI(ctx context.Context, g *Github, endpoint, method string, data any, throwError bool, timeout time.Duration) (any, *outbound.Response, error) {
	req := GithubRequest{Method: strings.ToUpper(method), Timeout: timeout, ConnectTimeout: timeout, anonymous: g.Public}
	switch req.Method {
	case "", http.MethodGet:
		// Only reads are tried again: a repeated POST could create a second pull request comment.
		req.Retry = retryGithub()
	case http.MethodPost, http.MethodPatch, http.MethodPut:
		if req.JSON = data; data == nil {
			req.JSON = noFields
		}
	}
	response, err := c.GithubDo(ctx, g, endpoint, req)
	if err != nil {
		return nil, nil, err
	}
	if !response.Successful() && throwError {
		reset := time.Unix(apiwrite.Int(response.Header.Get("X-RateLimit-Reset")), 0).UTC().Format(time.DateTime)
		return nil, response, fail(response.Status, "GitHub API call failed:<br>Error: "+message(response, "no error message found")+
			"<br>Rate Limit Status:<br>- Remaining Calls: "+response.Header.Get("X-RateLimit-Remaining")+"<br>- Reset Time: "+reset+" UTC")
	}
	return decode(response), response, nil
}

// GithubRateLimit is githubRateLimitMessage(): "" when the failure is not a rate limit.
func (c *Client) GithubRateLimit(response *outbound.Response) string {
	if response.Status != http.StatusForbidden && response.Status != http.StatusTooManyRequests {
		return ""
	}
	retryAfter, errRetry := strconv.ParseFloat(strings.TrimSpace(response.Header.Get("Retry-After")), 64)
	reset, errReset := strconv.ParseFloat(strings.TrimSpace(response.Header.Get("X-RateLimit-Reset")), 64)
	if response.Header.Get("X-RateLimit-Remaining") != "0" && errRetry != nil && !strings.Contains(strings.ToLower(message(response, "")), "rate limit") {
		return ""
	}
	at := c.Now().Add(time.Minute)
	switch {
	case errRetry == nil:
		at = c.Now().Add(time.Duration(retryAfter) * time.Second)
	case errReset == nil:
		at = time.Unix(int64(reset), 0)
	}
	text := "GitHub API rate limit exceeded. Try again after " + at.UTC().Format(time.DateTime) + " UTC. See https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api."
	if id := response.Header.Get("X-GitHub-Request-Id"); id != "" {
		text += " GitHub request ID: " + id + "."
	}
	return text
}
