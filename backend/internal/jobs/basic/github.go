package basic

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/outbound"
)

func init() {
	backoff := 3 * time.Second
	if os.Getenv("APP_ENV") == "local" {
		backoff = time.Second
	}
	live.Register("GithubAppPermissionJob", githubAppPermission, live.Options{Tries: 4, Backoff: []time.Duration{backoff}})
}

func githubAppPermission(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		App handoff.ModelRef `json:"github_app"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := refreshPermissions(ctx, d, args.App.ID)
	if err == nil || errors.Is(err, live.ErrMissingModel) {
		return err
	}
	// send_internal_notification() ignores its own errors.
	d.Queue.Push(context.WithoutCancel(ctx), handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", 0), "message": "GithubAppPermissionJob failed with: " + err.Error(),
	}})
	return err
}

func refreshPermissions(ctx context.Context, d *live.Deps, id int64) error {
	var url string
	var appID, installationID sql.NullInt64
	var key sql.NullString
	// githubAppPrivateKey(): the key must belong to the team of the app.
	err := d.DB.QueryRowContext(ctx, `SELECT g.api_url, g.app_id, g.installation_id, k.private_key FROM github_apps g
		LEFT JOIN private_keys k ON k.id = g.private_key_id AND k.team_id = g.team_id WHERE g.id = $1`, id).Scan(&url, &appID, &installationID, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	if err != nil {
		return err
	}
	if !key.Valid {
		return errors.New("Private key not found for this GitHub App.")
	}
	pemKey, err := cryptreader.String(d.Key, key.String)
	if err != nil {
		return err
	}
	token, err := githubJWT(pemKey, appID, d.Now())
	if err != nil {
		return err
	}
	rule := d.HTTP.GitSource()
	get := func(path string) (*outbound.Response, error) {
		return d.HTTP.Do(ctx, outbound.Request{
			Method: http.MethodGet, URL: url + path, Token: token, Rule: &rule, Redirects: outbound.SameOriginRedirects,
			Header: map[string]string{"Accept": "application/vnd.github+json"},
		})
	}
	response, err := get("/app")
	if err != nil {
		return err
	}
	if !response.Successful() {
		if err := clockInSync(response, d.Now()); err != nil {
			return err
		}
		return errors.New("Failed to fetch GitHub app permissions: " + string(response.Body))
	}
	app := object(response)
	permissions := app.Child("permissions")

	var installation *apiwrite.Map
	if installationID.Int64 != 0 {
		response, err := get(fmt.Sprintf("/app/installations/%d", installationID.Int64))
		if err != nil {
			return err
		}
		if !response.Successful() {
			return errors.New("Failed to fetch GitHub app installation permissions: " + string(response.Body))
		}
		installation = object(response)
	}

	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := u.Load("github_app", "id=$1", id)
		if err != nil {
			return err
		}
		if record == nil {
			return nil // PHP updates no row when the app was deleted meanwhile.
		}
		values := apiwrite.M()
		for _, name := range []string{"contents", "metadata", "pull_requests"} {
			values.Set(name, permissions.Get(name))
		}
		values.Set("deployments", installation.Child("permissions").Get("deployments"))
		if installation.Len() > 0 {
			values.Set("installation_account", installation.Child("account").Get("login"))
		}
		for _, name := range []string{"administration", "organization_self_hosted_runners", "actions"} {
			values.Set(name, permissions.Get(name))
		}
		values.Set("webhook_events", []any{})
		if app.Has("events") {
			values.Set("webhook_events", app.Get("events"))
		}
		if err := record.Fill(values); err != nil {
			return err
		}
		return u.Save(record)
	})
}

func object(response *outbound.Response) *apiwrite.Map {
	value, _ := apiwrite.Decode(response.Body)
	m, _ := value.(*apiwrite.Map)
	return m
}

// clockInSync is assertGithubClockInSync().
func clockInSync(response *outbound.Response, now time.Time) error {
	github, err := http.ParseTime(response.Header.Get("Date"))
	if err != nil {
		return nil
	}
	difference := math.Abs(github.Sub(now).Seconds())
	if difference <= 50 {
		return nil
	}
	return fmt.Errorf("System time is out of sync with GitHub API time:<br>- System time: %s UTC<br>- GitHub time: %s UTC<br>- Difference: %s seconds<br>Please synchronize your system clock.",
		now.UTC().Format(time.DateTime), github.UTC().Format(time.DateTime), strconv.FormatFloat(difference, 'f', -1, 64))
}

// githubJWT is generateGithubJwt(). RS256 has no randomness, so PHP makes the same token.
func githubJWT(pemKey string, appID sql.NullInt64, now time.Time) (string, error) {
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return "", errors.New("The private key of this GitHub App is not valid.")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if err != nil || !ok {
			return "", errors.New("The private key of this GitHub App is not valid.")
		}
		key = rsaKey
	}
	issuer := ""
	if appID.Valid {
		issuer = strconv.FormatInt(appID.Int64, 10)
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode([]byte(`{"typ":"JWT","alg":"RS256"}`)) + "." +
		encode(fmt.Appendf(nil, `{"iss":%q,"iat":%d,"exp":%d}`, issuer, now.Unix()-60, now.Unix()+480))
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", errors.New("The private key of this GitHub App cannot sign.")
	}
	return signed + "." + encode(signature), nil
}
