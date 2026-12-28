// Package sources serves the pages of the Git sources.
package sources

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.laravel.com/str"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/config"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

// provider is a kind of git source.
type provider struct {
	kind, label string
	// path of the API below the HTML URL. It is empty for GitHub.
	api string
	// owner is the column with the organization or the group.
	owner  string
	fields []string
}

var providers = []provider{
	{"github", "GitHub App", "", "organization", []string{"name", "organization", "api_url", "html_url", "custom_user", "custom_port", "is_system_wide", "use_for_pull_request_previews", "use_for_github_deployments", "use_for_github_runners"}},
	{"gitlab", "GitLab App", "/api/v4", "group_name", []string{"name", "html_url", "api_url", "custom_user", "custom_port", "is_system_wide", "group_name"}},
	{"gitea", "Gitea / Forgejo App", "/api/v1", "organization", []string{"name", "html_url", "api_url", "custom_user", "custom_port", "is_system_wide", "organization"}},
}

// The kinds of git source for the routes.
var Github, Gitlab, Gitea = providers[0], providers[1], providers[2]

func (p provider) apiURL(html string) string {
	if p.api != "" {
		return strings.TrimRight(html, "/") + p.api
	}
	api, _ := gitsource.GithubAPIURL(html)
	return api
}

func (p provider) path(c *webauth.Context, name, uuid string) string {
	return c.Path("source."+p.kind+"."+name, p.kind+"_app_uuid", uuid)
}

// source finds a git source of the session team or one of the whole instance, else 404.
func (p provider) source(c *webauth.Context, u *apiwrite.Unit) (*apiwrite.Record, error) {
	list, err := u.List(p.kind+"_app", "id", "uuid=$1 AND (team_id=$2 OR is_system_wide)", c.Params[p.kind+"_app_uuid"], c.Team.ID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, webauth.Missing(strings.ToUpper(p.kind[:1]) + p.kind[1:] + "App")
	}
	return list[0], nil
}

// managesSource is the update and delete ability of the source policies: an admin of the team of the source, or an admin of
// the instance for a source of the whole instance.
func managesSource(c *webauth.Context, source *apiwrite.Record) bool {
	shared := apiwrite.Bool(source.Get("is_system_wide"))
	return (shared || source.Raw("team_id") != nil) && manages(c, shared, apiwrite.Int(source.Raw("team_id")))
}

func manages(c *webauth.Context, shared bool, teamID int64) bool {
	if shared {
		return c.User.InstanceAdmin()
	}
	team := c.User.TeamByID(teamID)
	return team != nil && team.Admin()
}

// githubApp is source for a GitHub App.
func githubApp(c *webauth.Context, u *apiwrite.Unit) (*models.GithubApp, error) {
	source, err := Github.source(c, u)
	if err != nil {
		return nil, err
	}
	return models.Of[models.GithubApp](source)
}

func filled(value any) bool { return !webform.Blank(phpvalue.Plain(value)) }

// notEmpty is ! empty() of a text.
func notEmpty(value any) bool {
	text := apiwrite.String(value)
	return text != "" && text != "0"
}

func oauthConnected(source *apiwrite.Record) bool {
	return notEmpty(source.Get("access_token")) && notEmpty(source.Get("refresh_token"))
}

func githubConnected(app *models.GithubApp) bool {
	return app.IsPublic || app.AppID != nil && app.InstallationID != nil
}

// flashSessionMessages shows the messages that a redirect from a provider left in the session.
func flashSessionMessages(c *webauth.Context) {
	list := phpserialize.List()
	for _, kind := range []string{"error", "success"} {
		if text := c.Session.String(kind); text != "" {
			list.Append(webform.Notice(kind, webform.Escape(text)))
		}
	}
	if len(list.Items()) > 0 {
		c.Flash("toasts", list)
	}
}

func Index(c *webauth.Context) (*webauth.Response, error) {
	flashSessionMessages(c)
	rows := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		for _, p := range providers {
			list, err := u.List(p.kind+"_app", "id", "(team_id=$1 OR is_system_wide) AND NOT is_public", c.Team.ID)
			if err != nil {
				return err
			}
			for _, source := range list {
				owner, connected := source.Get(p.owner), false
				if p.kind == "github" {
					app, err := models.Of[models.GithubApp](source)
					if err != nil {
						return err
					}
					connected = githubConnected(app)
					if notEmpty(app.InstallationAccount) {
						owner = *app.InstallationAccount
					} else if owner, err = gitsource.NormalizeOrganization(owner); err != nil {
						return err
					}
				} else {
					connected = oauthConnected(source)
				}
				rows = append(rows, inertia.P("key", fmt.Sprintf("%s-%d", p.kind, source.ID()), "provider", p.kind, "name", source.Text("name"), "organization", owner,
					"isConnected", connected, "url", p.path(c, "show", source.UUID())))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	var create any
	if access.Allows("write", "", "", "") {
		if create, err = createForms(c); err != nil {
			return nil, err
		}
	}
	return c.Render("Source/Index", inertia.P("title", "Sources | Coolify", "sources", rows, "create", create))
}

// createForms is SourceController::createForms(). The search also shows the form for a GitHub App.
func createForms(c *webauth.Context) (inertia.Props, error) {
	var failed error
	form := func(kind string, shared bool, values ...any) inertia.Props {
		name, err := apiwrite.RandomName()
		failed = errors.Join(failed, err)
		all := inertia.P("name", name[:min(30, len(name))])
		all = append(all, inertia.P(values...)...)
		all = append(all, inertia.P("custom_user", "git", "custom_port", 22, "is_system_wide", false)...)
		return inertia.P("url", c.Path("source.create", "provider", kind), "canCreate", c.Team.Admin(), "showsSystemWide", shared && !c.Cloud(), "values", all)
	}
	hosted := func(host string) inertia.Props { return inertia.P("html_url", host, "api_url", host+"/api/v1") }
	forms := inertia.P("teamId", c.Team.ID,
		"github", form("github", c.User.InstanceAdmin(), "organization", "", "html_url", "https://github.com", "api_url", "https://api.github.com",
			"use_for_pull_request_previews", true, "use_for_github_deployments", true, "use_for_github_runners", false),
		"gitlab", form("gitlab", c.User.InstanceAdmin(), "group_name", "", "html_url", "https://gitlab.com", "api_url", "https://gitlab.com/api/v4"),
		"gitea", append(form("gitea", true, "organization", "", "html_url", "https://gitea.com", "api_url", "https://gitea.com/api/v1"),
			inertia.P("hostedProviders", inertia.P("gitea.com", hosted("https://gitea.com"), "codeberg.org", hosted("https://codeberg.org")))...))
	return forms, failed
}

// followHTMLURL changes the API URL with the HTML URL, unless the user changed the API URL. previous has the values that the
// server last saw.
func (p provider) followHTMLURL(form, values apiwrite.Input) {
	previous, _ := form.Get("previous").(*apiwrite.Map)
	html, isText := values.Get("html_url").(string)
	before, wasText := previous.Get("html_url").(string)
	api := previous.Get("api_url")
	if !isText || !wasText || html == before || !same(values.Get("api_url"), api) {
		return
	}
	if webform.Blank(api) || same(api, p.apiURL(before)) {
		values.Set("api_url", p.apiURL(html))
	}
}

// same is === for the scalar values of a form.
func same(a, b any) bool {
	switch a.(type) {
	case []any, *apiwrite.Map:
		return false
	}
	switch b.(type) {
	case []any, *apiwrite.Map:
		return false
	}
	return a == b
}

func (p provider) normalize(values apiwrite.Input) error {
	html, isText := values.Get("html_url").(string)
	if p.kind == "github" {
		organization := values.Get("organization")
		if _, ok := organization.(string); ok || organization == nil {
			organization, err := gitsource.NormalizeOrganization(organization)
			if err != nil {
				return err
			}
			values.Set("organization", organization)
		}
		if webform.Blank(values.Get("api_url")) && isText {
			values.Set("api_url", p.apiURL(html))
		}
		return nil
	}
	if isText {
		html = strings.TrimRight(html, "/")
		values.Set("html_url", html)
	}
	if api := values.Get("api_url"); filled(api) {
		if text, ok := api.(string); ok {
			values.Set("api_url", strings.TrimRight(text, "/"))
		}
	} else if isText {
		values.Set("api_url", p.apiURL(html))
	}
	return nil
}

const organizationRule = `regex:/\A[^\s\/?#]+\z/`

func (p provider) createRules(c *webauth.Context, values apiwrite.Input) []apiwrite.FieldRules {
	f, safe := apiwrite.F, gitURL(c)
	name, htmlURL, apiURL := f("name", "required|string"), f("html_url", "required", "string", "url", safe), f("api_url", "required", "string", "url", safe)
	rest := []apiwrite.FieldRules{f("custom_user", "required|string"), f("custom_port", "required|integer"), f("is_system_wide", "required|boolean")}
	if p.kind != "github" {
		return append(append([]apiwrite.FieldRules{name, htmlURL, apiURL}, rest...), f(p.owner, "nullable|string"))
	}
	presence := "nullable"
	if apiwrite.Bool(values.Get("use_for_github_runners")) {
		presence = "required"
	}
	return append(append([]apiwrite.FieldRules{name, f("organization", presence, "string", organizationRule), apiURL, htmlURL}, rest...),
		f("use_for_pull_request_previews", "required|boolean"), f("use_for_github_deployments", "required|boolean"), f("use_for_github_runners", "required|boolean"))
}

// gitURL is SafeExternalUrl::forGitSource().
func gitURL(c *webauth.Context) apiwrite.RuleFunc {
	client := c.Acting().HTTP
	return apiwrite.SafeURL(c, client, client.GitSource(), c.RouteURL("settings.advanced"))
}

const switchedTeam = "You switched to another team after this page was opened. Nothing was created. Reload the page and try again."

func Store(c *webauth.Context) (*webauth.Response, error) {
	at := slices.IndexFunc(providers, func(p provider) bool { return p.kind == c.Params["provider"] })
	if at < 0 {
		return nil, webauth.NotFound
	}
	p, form := providers[at], c.Form()
	refuse := func(status int, text string) (*webauth.Response, error) {
		return c.JSON(status, inertia.P("toast", webaction.Toast("error", text)))
	}
	if !c.Team.Admin() {
		return refuse(http.StatusForbidden, "This action is unauthorized.")
	}
	if apiwrite.Int(form.Get("teamId")) != c.Team.ID {
		return refuse(http.StatusBadRequest, switchedTeam)
	}
	values := apiwrite.Input{Map: apiwrite.M()}
	for _, field := range p.fields {
		values.Set(field, form.Get(field))
	}
	p.followHTMLURL(form, values)
	if err := p.normalize(values); err != nil {
		return nil, err
	}
	messages := apiwrite.Messages{}
	if p.kind == "github" {
		messages["organization.required"] = "GitHub Actions runners are registered at organization level. Enter the organization."
	}
	if errs := values.Validate(messages, p.createRules(c, values)...); errs.Any() {
		changed := inertia.Props{}
		for _, field := range []string{"organization", "html_url", "api_url"} {
			if values.Has(field) {
				changed = append(changed, inertia.Prop{Name: field, Value: values.Get(field)})
			}
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", webaction.FirstMessages(errs), "values", changed))
	}
	shared := apiwrite.Bool(values.Get("is_system_wide"))
	if shared && !c.User.InstanceAdmin() {
		return refuse(http.StatusForbidden, "This action is unauthorized.")
	}
	fields := apiwrite.M("name", values.Get("name"), "api_url", values.Get("api_url"), "html_url", values.Get("html_url"), "custom_user", values.Get("custom_user"),
		"custom_port", apiwrite.Int(values.Get("custom_port")), "is_system_wide", shared, p.owner, values.Get(p.owner), "team_id", c.Team.ID)
	switch p.kind {
	case "gitlab":
		fields.Set("webhook_token", str.Random(32))
	case "gitea":
		fields.Set("webhook_secret", str.Random(32))
	}
	var source *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		source, err = u.Create(p.kind+"_app", fields)
		return err
	})
	if err != nil {
		return nil, err
	}
	// The page of a new resource started the setup. The callback of the provider returns to it.
	if from := c.Session.Get("from"); len(from.Items()) > 0 {
		if from.Get("source_id") == nil {
			from.Set("source_id", phpserialize.From(source.ID()))
		}
		c.Session.Put("from", from)
	}
	target := p.path(c, "show", source.UUID())
	if p.kind == "github" {
		flag := map[bool]string{true: "1", false: "0"}
		target += "?previews=" + flag[apiwrite.Bool(values.Get("use_for_pull_request_previews"))] + "&deployments=" + flag[apiwrite.Bool(values.Get("use_for_github_deployments"))] +
			"&runners=" + flag[apiwrite.Bool(values.Get("use_for_github_runners"))]
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", target))
}

// setupState is App\Support\GitSourceSetupState: the provider sends the random text back, and its callback reads the entry once.
func setupState(c *webauth.Context, prefix string, fields ...any) (string, error) {
	state, entry := str.Random(64), phpserialize.List()
	for i := 0; i < len(fields); i += 2 {
		entry.Set(fields[i].(string), phpserialize.From(fields[i+1]))
	}
	entry.Set("user_id", phpserialize.From(c.User.ID))
	return state, c.App.Redis.Set(c, stateKey(c, prefix, state), entry.ForCache(), time.Hour).Err()
}

func stateKey(c *webauth.Context, prefix, state string) string {
	return fmt.Sprintf("%s%s:%x", c.App.CachePrefix, prefix, sha256.Sum256([]byte(state)))
}

func githubState(c *webauth.Context, app *models.GithubApp, action string) (string, error) {
	return setupState(c, "github-app-setup-state", "action", action, "github_app_id", app.ID, "team_id", app.TeamID)
}

// endpoints are the addresses at which a provider can reach this instance.
type endpoints struct {
	domain, ipv4, ipv6, app string
}

// readEndpoints reads the addresses of the instance. The IP addresses of Coolify Cloud stay private.
func readEndpoints(c *webauth.Context, brackets bool) (endpoints, error) {
	e := endpoints{app: config.Get().App.URL}
	err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(fqdn,''),COALESCE(public_ipv4,''),COALESCE(public_ipv6,'') FROM instance_settings WHERE id=0`).Scan(&e.domain, &e.ipv4, &e.ipv6)
	if c.Cloud() {
		e.ipv4, e.ipv6 = "", ""
	}
	port := ":" + config.Get().Port
	if e.ipv4 != "" {
		e.ipv4 = "http://" + e.ipv4 + port
	}
	if e.ipv6 != "" {
		if address, err := netip.ParseAddr(e.ipv6); err == nil && address.Is6() && brackets {
			e.ipv6 = "[" + address.String() + "]"
		}
		e.ipv6 = "http://" + e.ipv6 + port
	}
	return e, err
}

func (e endpoints) all() []string {
	return slices.DeleteFunc([]string{e.domain, e.ipv4, e.ipv6, e.app}, func(address string) bool { return address == "" })
}

// first is the address that a source uses until the user chooses one. Coolify Cloud always uses its own.
func (e endpoints) first(c *webauth.Context) string {
	if !choosesEndpoint(c) {
		return e.app
	}
	if all := e.all(); len(all) > 0 {
		return all[0]
	}
	return ""
}

// choosesEndpoint tells whether the user can choose the address that a Git provider calls.
func choosesEndpoint(c *webauth.Context) bool { return !c.Cloud() || c.App.Env == "local" }

func endpointOptions(addresses []string) []inertia.Props {
	out := []inertia.Props{}
	for _, address := range addresses {
		out = append(out, inertia.P("value", address, "label", "Use "+address))
	}
	return out
}

// public is GitSourceSetupState::hasPublicWebhookEndpoint().
func (e endpoints) public() bool {
	if e.domain+e.ipv4+e.ipv6 != "" {
		return true
	}
	parsed, _ := phpvalue.ParseURL(e.app)
	host := strings.ToLower(strings.Trim(parsed.Host, "[]"))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return true
	}
	address = address.Unmap()
	return address.IsGlobalUnicast() && !address.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(address)
}

func teamKeys(c *webauth.Context) ([]inertia.Props, error) {
	out := []inertia.Props{}
	err := webshell.Rows(c, `SELECT id,name FROM private_keys WHERE team_id=$1 ORDER BY id`, func(rows *sql.Rows) error {
		var id int64
		var name string
		err := rows.Scan(&id, &name)
		out = append(out, inertia.P("value", id, "label", name))
		return err
	}, c.Team.ID)
	return out, err
}

// use is an application that a git source serves.
type use struct{ project, projectUUID, environment, environmentUUID, name, uuid, repository, branch string }

func (a use) link(c *webauth.Context) string {
	return c.Path("project.application.configuration", "project_uuid", a.projectUUID, "environment_uuid", a.environmentUUID, "application_uuid", a.uuid)
}

// usesOf are the applications of the session team that the user can see and that use the source.
func (p provider) usesOf(c *webauth.Context, id int64) ([]use, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	rows, err := c.App.DB.QueryContext(c, `SELECT p.name,p.uuid,e.name,e.uuid,a.name,a.uuid,COALESCE(a.git_repository,''),COALESCE(a.git_branch,'') FROM applications a
 JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE a.source_type=$1 AND a.source_id=$2 AND a.deleted_at IS NULL AND p.team_id=$3 ORDER BY a.id`, apiwrite.ModelOf(p.kind+"_app").Class, id, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []use{}
	for rows.Next() {
		var a use
		if err := rows.Scan(&a.project, &a.projectUUID, &a.environment, &a.environmentUUID, &a.name, &a.uuid, &a.repository, &a.branch); err != nil {
			return nil, err
		}
		if access.Allows("read", a.projectUUID, a.environmentUUID, a.uuid) {
			list = append(list, a)
		}
	}
	slices.SortStableFunc(list, func(a, b use) int { return application.CompareNaturalCase(a.name, b.name) })
	return list, rows.Err()
}

// Destroy is App\Actions\Source\DeleteGitSource.
func (p provider) Destroy(c *webauth.Context) (*webauth.Response, error) {
	err := p.change(c, func(u *apiwrite.Unit, source *apiwrite.Record) error {
		if count, err := u.SourceApplications(source); err != nil {
			return err
		} else if count > 0 {
			return webaction.Refusal("This source is being used by an application. Please delete all applications first.")
		}
		if p.kind == "github" {
			if runners, err := u.Exists(`github_runner_configs WHERE github_app_id=$1 AND is_enabled UNION ALL
 SELECT 1 FROM github_runner_executions WHERE github_app_id=$1 AND status IN ('provisioning','idle','running')`, source.ID()); err != nil {
				return err
			} else if runners {
				return webaction.Refusal("You cannot delete this GitHub App because servers use it for GitHub Actions runners. Disable the runners on these servers and wait for running jobs to finish first.")
			}
		}
		return u.Delete(source)
	})
	if err != nil {
		return answerSource(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("source.all")))
}

// change runs a write on the source for a user who can update it.
func (p provider) change(c *webauth.Context, write func(*apiwrite.Unit, *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		source, err := p.source(c, u)
		if err != nil {
			return err
		}
		if !managesSource(c, source) {
			return webauth.Forbidden
		}
		return write(u, source)
	})
}

// answerSource is the error toast of an action, or the 404 of an unknown source.
func answerSource(c *webauth.Context, err error) (*webauth.Response, error) {
	if gone := (*webauth.Abort)(nil); errors.As(err, &gone) && gone.Status == http.StatusNotFound {
		return nil, err
	}
	return webaction.AnswerError(c, err)
}

// answerProvider is answerSource for an action that asks the provider: PHP shows the text of each failure.
func answerProvider(c *webauth.Context, err error) (*webauth.Response, error) {
	var (
		database *pgconn.PgError
		abort    *webauth.Abort
	)
	if errors.As(err, &database) || errors.As(err, &abort) {
		return answerSource(c, err)
	}
	return webaction.AnswerToast(c, "error", err.Error())
}

func client(c *webauth.Context) *gitsource.Client {
	d := webshell.Jobs(c)
	return gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)
}

// textValue is a text field of a form as the pages read it: null for an empty value or a list.
func textValue(form apiwrite.Input, field string) any {
	value := form.Get(field)
	switch value.(type) {
	case nil, []any, *apiwrite.Map:
		return nil
	}
	if text := apiwrite.String(value); text != "" {
		return text
	}
	return nil
}

func intValue(form apiwrite.Input, field string) any {
	if n, ok := webaction.Numeric(form.Get(field)); ok {
		return n
	}
	return textValue(form, field)
}

func boolValue(form apiwrite.Input, field string) any {
	if on, ok := form.Get(field).(bool); ok {
		return on
	}
	return textValue(form, field)
}

// teamKeyRule is Rule::exists('private_keys', 'id') for the keys of a team.
func teamKeyRule(u *apiwrite.Unit, team int64) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, _ string, value any) []string {
		if found, err := models.ExistsOwned[models.PrivateKey](u.Ctx, team, "id=$2", apiwrite.Int(value)); err == nil && found {
			return nil
		}
		return []string{"The selected :attribute is invalid."}
	}
}

// GithubForm is SearchController::githubForm(): the form for a new GitHub App in the search.
func GithubForm(c *webauth.Context) (inertia.Props, error) {
	forms, err := createForms(c)
	return inertia.P("teamId", forms.Get("teamId"), "form", forms.Get("github")), err
}
