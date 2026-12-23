package basic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/gitsource"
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
	issuer := ""
	if appID.Valid {
		issuer = strconv.FormatInt(appID.Int64, 10)
	}
	token, err := gitsource.SignGithubJWT(pemKey, issuer, d.Now())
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
		if err := gitsource.GithubClockInSync(response, d.Now()); err != nil {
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
