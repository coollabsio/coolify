package sources

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

// pullState takes the entry of setupState out of the cache, so that a state works once.
func pullState(c *webauth.Context, prefix, state string) (*phpserialize.Value, error) {
	raw, err := c.App.Redis.GetDel(c, stateKey(c, prefix, state)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return phpserialize.FromCache(raw)
}

func (p provider) show(c *webauth.Context, uuid string) *webauth.Response {
	return c.Redirect(p.path(c, "show", uuid))
}

// githubSetup reads the app whose setup the state belongs to. Without a valid state it answers with a redirect.
func githubSetup(c *webauth.Context, action string) (*models.GithubApp, *webauth.Response, error) {
	var entry *phpserialize.Value
	if state := c.Input.String("state"); state != "" {
		var err error
		if entry, err = pullState(c, "github-app-setup-state", state); err != nil {
			return nil, nil, err
		}
	}
	if known, _ := entry.Get("action").Str(); known != action {
		if c.ExpectsJSON() {
			return nil, nil, webauth.NotFound
		}
		return nil, c.Redirect(c.Path("source.all")), nil
	}
	// The state belongs to the user who started the setup. Another user could else finish it with own permissions.
	if user, ok := entry.Get("user_id").Integer(); !ok || user != c.User.ID {
		return nil, nil, webaction.Refused
	}
	// The user may have opened another team while on GitHub, so the team of the state counts.
	team, _ := entry.Get("team_id").Integer()
	if c.User.TeamByID(team) == nil {
		return nil, nil, webaction.Refused
	}
	id, _ := entry.Get("github_app_id").Integer()
	var app *models.GithubApp
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		app, err = models.Load[models.GithubApp](u.Ctx, "id=$1 AND team_id=$2", id, team)
		return err
	})
	switch {
	case err != nil:
		return nil, nil, err
	case app == nil:
		return nil, nil, webauth.Missing("GithubApp")
	case !manages(c, app.IsSystemWide, app.TeamID):
		return nil, nil, webaction.Refused
	}
	if c.Team.ID != team {
		if _, err := c.SwitchTeam(team); err != nil {
			return nil, nil, err
		}
	}
	return app, nil, nil
}

// GithubRedirect stores the credentials of the GitHub App that the user made from the manifest of the page.
func GithubRedirect(c *webauth.Context) (*webauth.Response, error) {
	code := c.Input.String("code")
	if apiwrite.Blank(code) {
		return nil, unprocessable("Missing GitHub App manifest code.")
	}
	app, answer, err := githubSetup(c, "manifest")
	if err != nil || answer != nil {
		return answer, err
	}
	if app.AppID != nil || app.PrivateKeyID != nil || slices.ContainsFunc([]any{app.ClientID, app.ClientSecret.Text(c.App.Crypt), app.WebhookSecret.Text(c.App.Crypt)}, apiwrite.Filled) {
		return nil, &webauth.Abort{Status: http.StatusForbidden, Message: "GitHub App credentials are already configured."}
	}
	made, err := client(c).ConvertManifest(c, app.APIURL, code)
	if err != nil {
		return nil, err
	}
	for _, field := range []string{"id", "slug", "client_id", "client_secret", "pem", "webhook_secret"} {
		if made == nil || !apiwrite.Filled(made.Get(field)) {
			return nil, unprocessable("GitHub App manifest conversion response is incomplete.")
		}
	}
	organization, mismatch, err := githubOwner(phpvalue.Plain(app.Organization), made.Get("owner"))
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		key, err := models.Create[models.PrivateKey](u.Ctx, apiwrite.M("name", "github-app-"+apiwrite.String(made.Get("slug")), "private_key", made.Get("pem"), "team_id", app.TeamID, "is_git_related", true))
		if err != nil {
			return err
		}
		fresh, err := models.Load[models.GithubApp](u.Ctx, "id=$1", app.ID)
		if err != nil || fresh == nil {
			return errors.Join(err, webauth.NotFound)
		}
		return models.Update(u.Ctx, fresh, apiwrite.M("name", made.Get("slug"), "app_id", made.Get("id"), "client_id", made.Get("client_id"), "client_secret", made.Get("client_secret"),
			"webhook_secret", made.Get("webhook_secret"), "private_key_id", key.ID, "organization", organization))
	})
	if err != nil {
		return nil, err
	}
	if mismatch != "" {
		c.Session.Flash("error", mismatch)
	}
	return Github.show(c, app.UUID), nil
}

func unprocessable(message string) error {
	return &webauth.Abort{Status: http.StatusUnprocessableEntity, Message: message}
}

// githubOwner is the organization that owns a new app, and a warning when it is not the wanted one: GitHub makes the app on
// the account in its form, which can be another one.
func githubOwner(wanted, owner any) (organization any, warning string, err error) {
	login, kind := phpvalue.Dig(owner, "login"), phpvalue.Dig(owner, "type")
	if !apiwrite.Filled(login) {
		return wanted, "", nil
	}
	requested, err := gitsource.NormalizeOrganization(wanted)
	if err != nil {
		return nil, "", err
	}
	if kind == "Organization" {
		organization = login
	}
	if !apiwrite.Filled(requested) || organization != nil && strings.EqualFold(apiwrite.String(requested), apiwrite.String(login)) {
		return organization, "", nil
	}
	name, other := phpvalue.EscapeHTML(apiwrite.String(login)), phpvalue.EscapeHTML(apiwrite.String(requested))
	account := "account " + name
	if kind == "User" {
		account = "personal " + account
	}
	return organization, "GitHub registered this GitHub App on your " + account + ", not on the organization " + other + ". It can only be installed on " + name +
		". Make sure that your GitHub user is an owner or a GitHub App manager of " + other + ", then delete this GitHub App on GitHub and in Coolify, and create it again.", nil
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// GithubInstall stores the installation of a GitHub App on an account.
func GithubInstall(c *webauth.Context) (*webauth.Response, error) {
	action, installation := c.Input.String("setup_action"), c.Input.String("installation_id")
	if action != "install" && action != "update" {
		return nil, unprocessable("Invalid GitHub App setup action.")
	}
	if !digits.MatchString(installation) {
		return nil, unprocessable("Missing GitHub App installation id.")
	}
	id, err := strconv.ParseInt(installation, 10, 64)
	if err != nil {
		return nil, err
	}
	if action == "update" {
		return openInstallation(c, id)
	}
	app, answer, err := githubSetup(c, "install")
	if err != nil || answer != nil {
		return answer, err
	}
	git := client(c)
	source, err := git.Github(c, app.ID)
	if err != nil {
		return nil, err
	}
	found, reason := verifyInstallation(c, git, source, installation)
	if reason != "" {
		log.Printf("the installation %s of the GitHub App %d could not be verified: %s", installation, app.ID, reason)
		message := "GitHub App installation could not be verified: " + reason
		if c.ExpectsJSON() {
			return nil, &webauth.Abort{Status: http.StatusForbidden, Message: message}
		}
		c.Session.Flash("error", message)
		return Github.show(c, app.UUID), nil
	}
	replaces := replacesInstallation(c, git, source, installation, found)
	var saved *apiwrite.Record
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		if replaces {
			saved, err = u.Load("github_app", "id=$1", app.ID)
		} else {
			saved, err = installationSource(c, u, app.ID, id)
		}
		if err != nil || saved == nil {
			return errors.Join(err, webauth.NotFound)
		}
		if err := saved.Fill(apiwrite.M("installation_id", id, "installation_account", phpvalue.Dig(found, "account.login"), "deployments", phpvalue.Dig(found, "permissions.deployments"))); err != nil {
			return err
		}
		return u.Save(saved)
	})
	if err != nil {
		return nil, err
	}
	if saved.ID() != app.ID {
		c.Session.Flash("success", "Added a new source for this installation. Each account that installs the GitHub App has its own source.")
	}
	return Github.show(c, saved.UUID()), nil
}

// openInstallation opens the source of an installation whose settings the user changed on GitHub.
func openInstallation(c *webauth.Context, installation int64) (*webauth.Response, error) {
	var list []*models.GithubApp
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		list, err = models.List[models.GithubApp](u.Ctx, "id", "(team_id=$1 OR is_system_wide) AND installation_id=$2", c.Team.ID, installation)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return c.Redirect(c.Path("source.all")), nil
	}
	return Github.show(c, list[0].UUID), nil
}

var tag = regexp.MustCompile(`<[^>]*>`)

// verifyInstallation asks GitHub whether the installation belongs to the app: the ID comes from the address of the request.
func verifyInstallation(c *webauth.Context, git *gitsource.Client, source *gitsource.Github, installation string) (found any, reason string) {
	if !source.AppID.Valid || !source.HasKey() {
		return nil, "The GitHub App ID or private key is missing."
	}
	response, found, err := git.Installation(c, source, installation)
	if err == nil && !response.Successful() {
		err = gitsource.GithubClockInSync(response, c.App.Now())
	}
	if unreadableKey(err) {
		return nil, unreadable
	}
	if err != nil {
		return nil, tag.ReplaceAllString(strings.ReplaceAll(err.Error(), "<br>", " "), "")
	}
	if !response.Successful() {
		message := phpvalue.Dig(found, "message")
		if message == nil {
			message = "no error message found"
		}
		return nil, fmt.Sprintf("GitHub API returned HTTP %d: %s", response.Status, apiwrite.String(message))
	}
	if apiwrite.String(phpvalue.Dig(found, "app_id")) != strconv.FormatInt(source.AppID.Int64, 10) {
		return nil, "The installation belongs to a different GitHub App."
	}
	return found, ""
}

// replacesInstallation tells whether the installation takes the place of the one that the source has: the source has none, or
// the old one is gone, or both are on the same account. An installation on another account must not replace the one that
// applications use.
func replacesInstallation(c *webauth.Context, git *gitsource.Client, source *gitsource.Github, installation string, found any) bool {
	if !source.InstallationID.Valid || strconv.FormatInt(source.InstallationID.Int64, 10) == installation {
		return true
	}
	response, old, err := git.Installation(c, source, strconv.FormatInt(source.InstallationID.Int64, 10))
	if err != nil {
		return false
	}
	if response.Status == http.StatusNotFound {
		return true
	}
	was, is := phpvalue.Dig(old, "account.id"), phpvalue.Dig(found, "account.id")
	return response.Successful() && (was == nil) == (is == nil) && apiwrite.String(was) == apiwrite.String(is)
}

// installationSource is the source of the team for an installation on another account. It can be new.
func installationSource(c *webauth.Context, u *apiwrite.Unit, id, installation int64) (*apiwrite.Record, error) {
	fresh, err := u.Load("github_app", "id=$1", id)
	if err != nil || fresh == nil {
		return nil, err
	}
	known, err := u.List("github_app", "id", "team_id=$1 AND api_url=$2 AND app_id=$3 AND installation_id=$4", fresh.Raw("team_id"), fresh.Get("api_url"), fresh.Get("app_id"), installation)
	if err != nil {
		return nil, err
	}
	if len(known) > 0 {
		return known[0], nil
	}
	// Runner groups and approved permissions belong to one installation.
	source := u.Replicate(fresh, "uuid", "installation_id", "installation_account", "deployments", "runner_group_id")
	return source, source.Set("is_system_wide", apiwrite.Bool(fresh.Get("is_system_wide")) && c.User.InstanceAdmin())
}

// Redirect stores the tokens of a GitLab or Gitea source after the user allowed the access.
func (p provider) Redirect(c *webauth.Context) (*webauth.Response, error) {
	refuse := func(text string) (*webauth.Response, error) {
		c.Session.Flash("error", text)
		return c.Redirect(c.Path("source.all")), nil
	}
	name := map[string]string{"gitlab": "GitLab", "gitea": "Gitea"}[p.kind]
	code, state := c.Input.String("code"), c.Input.String("state")
	if !apiwrite.Bool(code) || !apiwrite.Bool(state) {
		return refuse("Invalid " + name + " OAuth callback. Missing code or state.")
	}
	entry, err := pullState(c, p.kind+"-app-oauth-state", state)
	if err != nil {
		return nil, err
	}
	// The state belongs to the team and to the user who started the authorization.
	team, hasTeam := entry.Get("team_id").Integer()
	user, ok := entry.Get("user_id").Integer()
	if !hasTeam || !ok || user != c.User.ID || team != c.Team.ID {
		return refuse("Invalid or expired " + name + " OAuth state. Please start the authorization again.")
	}
	id, _ := entry.Get(p.kind + "_app_id").Integer()
	var record *apiwrite.Record
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		record, err = u.Load(p.kind+"_app", "id=$1", id)
		return err
	}); err != nil {
		return nil, err
	}
	if record == nil {
		return refuse(webauth.Missing(strings.ToUpper(p.kind[:1]) + p.kind[1:] + "App").Message)
	}
	if !managesSource(c, record) {
		return refuse("You are not authorized to connect this " + p.label + ".")
	}
	git := client(c)
	open := map[string]func() (*gitsource.OAuth, error){
		"gitlab": func() (*gitsource.OAuth, error) { return git.Gitlab(c, id) }, "gitea": func() (*gitsource.OAuth, error) { return git.Gitea(c, id) }}
	source, err := open[p.kind]()
	if err != nil {
		return refuse(err.Error())
	}
	tokens, reason, err := git.Authorize(c, source, code)
	switch {
	case err != nil:
		return refuse(err.Error())
	case reason != "":
		c.Session.Flash("error", name+" OAuth failed: "+reason)
		return p.show(c, record.UUID()), nil
	}
	scope, _ := entry.Get("scope").Str()
	prefix := ""
	if p.kind == "gitlab" && scope == cloneScope {
		if tokens.Scope != nil && tokens.Scope != cloneScope {
			c.Session.Flash("error", "GitLab returned a token with other scopes than "+cloneScope+". Please start the authorization again.")
			return p.show(c, record.UUID()), nil
		}
		prefix = "clone_"
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		fresh, err := u.Load(p.kind+"_app", "id=$1", id)
		if err != nil || fresh == nil {
			return errors.Join(err, webauth.NotFound)
		}
		if !managesSource(c, fresh) {
			return webauth.Forbidden
		}
		record = fresh
		if err := fresh.Fill(apiwrite.M(prefix+"access_token", tokens.Access, prefix+"refresh_token", tokens.Refresh, prefix+"expires_at", c.App.Now().Unix()+tokens.Lifetime)); err != nil {
			return err
		}
		return u.Save(fresh)
	})
	if err != nil {
		return nil, err
	}
	renew := entry.Get("renew_main_token")
	if prefix == "clone_" && (!oauthConnected(record) || renew.Kind() == phpserialize.Bool && renew.Truthy()) {
		address, err := gitlabAuthorizationURL(c, record, apiScope, false)
		if err != nil {
			return nil, err
		}
		return c.Redirect(address), nil
	}
	return p.show(c, record.UUID()), nil
}
