package webaccount

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/apiwriteapps"
	"app/internal/apiwritecreds"
	"app/internal/cryptreader"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/jobs/basic"
	"app/internal/webauth"
	"app/internal/webform"
)

var github = providers[0]

func registerGithub(app *webauth.App) {
	for _, tab := range []string{"show", "permissions", "resources", "danger"} {
		app.Handle("source.github."+tab, func(c *webauth.Context) (*webauth.Response, error) { return githubPage(c, tab) })
	}
	app.Handle("source.github.save", saveGithub)
	app.Handle("source.github.check-permissions", checkGithubPermissions)
	app.Handle("source.github.test-connection", testGithub)
	app.Handle("source.github.sync-name", syncGithub)
	app.Handle("source.github.manual", registerManually)
	app.Handle("source.github.delete", github.deleteSource)
}

// resume sends the user back to the page of the new resource that started the setup of the app.
func resume(c *webauth.Context, app *apiwrite.Record) *webauth.Response {
	from := c.Session.Get("from")
	if !notEmpty(app.Get("installation_id")) || len(from.Items()) == 0 {
		return nil
	}
	c.Session.Forget("from")
	if id, ok := from.Get("source_id").Integer(); !ok || id != app.ID() {
		return nil
	}
	route, _ := from.Get("back").Str()
	value := func(name string) string {
		text, _ := from.Get("parameters").Get(name).Str()
		return text
	}
	target, separator := c.RouteURL(route, "project_uuid", value("project_uuid"), "environment_uuid", value("environment_uuid")), "?"
	for _, name := range []string{"type", "destination"} {
		if text := value(name); text != "" {
			target, separator = target+separator+name+"="+strings.ReplaceAll(url.QueryEscape(text), "+", "%20"), "&"
		}
	}
	return c.Redirect(target)
}

var githubTabs = []struct{ label, route, key, icon string }{
	{"General", "source.github.show", "general", "settings"},
	{"Permissions", "source.github.permissions", "permissions", "keys"},
	{"Resources", "source.github.resources", "resources", "grid"},
	{"Danger Zone", "source.github.danger", "danger", "danger"},
}

func githubPage(c *webauth.Context, tab string) (*webauth.Response, error) {
	var app *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		app, err = github.source(c, u)
		return err
	})
	if err != nil {
		return nil, err
	}
	flashSessionMessages(c)
	if back := resume(c, app); back != nil {
		return back, nil
	}
	if tab == "show" {
		tab = "general"
	}
	updates, name, page := managesSource(c, app), app.Text("name"), app.Text("html_url")
	shown, uuid, registered := apiwriteapps.Kebab(name), app.UUID(), filled(app.Get("app_id"))
	settings := gitsource.SettingsURL(page, app.Text("organization"), shown) + "/permissions"
	var installation, rename, derived any
	if updates {
		state, err := githubState(c, app, "install")
		if err != nil {
			return nil, err
		}
		installation, rename = gitsource.InstallURL(app, shown, state), gitsource.SettingsURL(page, app.Text("organization"), name)
	}
	if api, err := apiwritecreds.GithubAPIURL(page); err == nil {
		derived = api
	}
	title := name
	if !notEmpty(title) {
		title = "GitHub App"
	}
	props := inertia.P("title", title+" | Sources | Coolify", "activeTab", tab, "isRegistered", registered,
		"githubApp", inertia.P("uuid", uuid, "name", name, "displayName", shown, "derivedApiUrl", derived, "organization", app.Get("organization"),
			"isInstalled", filled(app.Get("installation_id")), "isConnected", githubConnected(app)),
		"can", inertia.P("update", updates, "delete", updates, "create", c.Team.Admin(), "makeSystemWide", c.User.InstanceAdmin()), "isCloud", c.Cloud(),
		"urls", inertia.P("save", github.path(c, "save", uuid), "checkPermissions", github.path(c, "check-permissions", uuid), "testConnection", github.path(c, "test-connection", uuid),
			"syncName", github.path(c, "sync-name", uuid), "manual", github.path(c, "manual", uuid), "delete", github.path(c, "delete", uuid), "settings", c.Path("settings.index"),
			"installation", installation, "rename", rename, "permissions", settings))
	if !registered {
		registration, err := githubRegistration(c, app, updates, shown)
		if err != nil {
			return nil, err
		}
		return c.Render("Source/Github", append(props, inertia.P("registration", registration)...))
	}
	menu, links := []inertia.Props{}, []webform.Link{}
	for _, entry := range githubTabs {
		menu = append(menu, inertia.P("label", entry.label, "key", entry.key, "icon", entry.icon, "href", c.Path(entry.route, "github_app_uuid", uuid)))
		links = append(links, webform.Link{Label: entry.label, Route: entry.route})
	}
	search, err := webform.SearchItems(c, "GitHub App", links, "github_app_uuid", uuid)
	if err != nil {
		return nil, err
	}
	keys, err := teamKeys(c)
	if err != nil {
		return nil, err
	}
	applications := []inertia.Props{}
	if tab == "resources" {
		uses, err := usesOf(c, app)
		if err != nil {
			return nil, err
		}
		for _, a := range uses {
			applications = append(applications, inertia.P("project", a.project, "environment", a.environment, "name", a.name, "type", "Application", "href", a.link(c)))
		}
	}
	return c.Render("Source/Github", append(props, inertia.P("menu", menu, "searchItems", search,
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Sources", "backTitle", "Back to Integrations", "name", title)},
		"form", githubForm(app, updates, shown), "installationAccount", app.Get("installation_account"), "privateKeys", keys,
		"permissions", githubPermissions(app), "applications", applications)...))
}

func githubForm(app *apiwrite.Record, updates bool, name string) inertia.Props {
	secret := func(field string) any {
		if updates {
			return app.Get(field)
		}
		return nil
	}
	return inertia.P("name", name, "organization", app.Get("organization"), "apiUrl", app.Get("api_url"), "htmlUrl", app.Get("html_url"), "customUser", app.Get("custom_user"),
		"customPort", app.Get("custom_port"), "appId", app.Get("app_id"), "installationId", app.Get("installation_id"), "clientId", app.Get("client_id"),
		"clientSecret", secret("client_secret"), "webhookSecret", secret("webhook_secret"), "isSystemWide", apiwrite.Bool(app.Get("is_system_wide")), "privateKeyId", app.Get("private_key_id"))
}

func githubPermissions(app *apiwrite.Record) inertia.Props {
	events := []string{}
	for _, event := range elements(app.Get("webhook_events")) {
		events = append(events, apiwrite.String(event))
	}
	deployments, runners := []string{}, []string{}
	if app.Get("deployments") != "write" {
		deployments = append(deployments, `Repository permission "Deployments": write`)
	}
	if webform.Blank(app.Get("organization")) {
		runners = append(runners, "An organization (runners are registered at organization level)")
	}
	if app.Get("organization_self_hosted_runners") != "write" {
		runners = append(runners, `Organization permission "Self-hosted runners": write`)
	}
	if actions := app.Get("actions"); actions != "read" && actions != "write" {
		runners = append(runners, `Repository permission "Actions": read`)
	}
	if !slices.Contains(events, "workflow_job") {
		runners = append(runners, `Webhook event "Workflow job"`)
	}
	return inertia.P("contents", app.Get("contents"), "metadata", app.Get("metadata"), "pullRequests", app.Get("pull_requests"), "deployments", app.Get("deployments"),
		"organizationSelfHostedRunners", app.Get("organization_self_hosted_runners"), "actions", app.Get("actions"), "webhookEvents", strings.Join(events, ", "),
		"missingDeploymentRequirements", deployments, "missingRunnerRequirements", runners)
}

// githubRegistration is the step of an app that GitHub does not know yet.
func githubRegistration(c *webauth.Context, app *apiwrite.Record, updates bool, shown string) (inertia.Props, error) {
	addresses, err := readEndpoints(c, true)
	if err != nil {
		return nil, err
	}
	organization, form := app.Get("organization"), c.Form()
	var manifest, hook any
	if updates {
		state, err := githubState(c, app, "manifest")
		if err != nil {
			return nil, err
		}
		if address := webauth.Setting("SERVEO_URL", ""); address != "" {
			hook = address
		}
		manifest = inertia.P("name", shown, "organization", organization, "htmlUrl", app.Get("html_url"), "state", state, "isDev", c.App.Env == "local", "devWebhook", hook)
	}
	return inertia.P("showEndpointChoice", choosesEndpoint(c), "endpointOptions", endpointOptions(addresses.all()), "webhookEndpoint", addresses.first(c), "hasPublicWebhookEndpoint", addresses.public(),
		"previewDeploymentPermissions", !form.Has("previews") || truthy(form.Get("previews")), "githubRunners", filled(organization) && truthy(form.Get("runners")),
		"hasOrganization", filled(organization), "manifest", manifest), nil
}

func saveGithub(c *webauth.Context) (*webauth.Response, error) {
	form, values := c.Form(), apiwrite.Input{Map: apiwrite.M()}
	for _, field := range []string{"name", "organization", "apiUrl", "htmlUrl", "customUser", "clientId", "clientSecret", "webhookSecret"} {
		values.Set(field, textValue(form, field))
	}
	for _, field := range []string{"customPort", "appId", "installationId", "privateKeyId"} {
		values.Set(field, intValue(form, field))
	}
	values.Set("isSystemWide", boolValue(form, "isSystemWide"))
	organization, err := apiwritecreds.NormalizeOrganization(values.Get("organization"))
	if err != nil {
		return nil, err
	}
	values.Set("organization", organization)
	if webform.Blank(values.Get("apiUrl")) {
		values.Set("apiUrl", github.apiURL(values.Text("htmlUrl")))
	}
	var invalid *apiwrite.Errors
	err = github.change(c, func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := sharesSource(c, app, values); err != nil {
			return err
		}
		f, safe := apiwrite.F, gitURL(c)
		invalid = values.Validate(nil, f("name", "required|string"), f("organization", "nullable", "string", organizationRule), f("apiUrl", "required", "string", "url", safe),
			f("htmlUrl", "required", "string", "url", safe), f("customUser", "required|string"), f("customPort", "required|integer"), f("appId", "nullable|integer"),
			f("installationId", "nullable|integer"), f("clientId", "nullable|string"), f("clientSecret", "nullable|string"), f("webhookSecret", "nullable|string"),
			f("isSystemWide", "required|boolean"), f("privateKeyId", "nullable", "integer", teamKeyRule(u, app.Raw("team_id"))))
		if invalid.Any() {
			return nil
		}
		return saveSource(u, app, values, "name", "name", "organization", "organization", "api_url", "apiUrl", "html_url", "htmlUrl", "custom_user", "customUser", "custom_port", "customPort",
			"app_id", "appId", "installation_id", "installationId", "client_id", "clientId", "client_secret", "clientSecret", "webhook_secret", "webhookSecret",
			"is_system_wide", "isSystemWide", "private_key_id", "privateKeyId")
	})
	if err != nil {
		return answerSource(c, err)
	}
	if invalid.Any() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", firstMessages(invalid)))
	}
	return answerToast(c, "success", "Github App updated.")
}

// sharesSource refuses a user who gives a source to the whole instance without the right to do it.
func sharesSource(c *webauth.Context, source *apiwrite.Record, values apiwrite.Input) error {
	if apiwrite.Bool(values.Get("isSystemWide")) && !apiwrite.Bool(source.Get("is_system_wide")) && !c.User.InstanceAdmin() {
		return webauth.Forbidden
	}
	return nil
}

// saveSource sets pairs of a column and the form field with its value.
func saveSource(u *apiwrite.Unit, source *apiwrite.Record, values apiwrite.Input, pairs ...string) error {
	for i := 0; i < len(pairs); i += 2 {
		if err := source.Set(pairs[i], values.Get(pairs[i+1])); err != nil {
			return err
		}
	}
	return u.Save(source)
}

// wrongKey is GithubAppToast::UNSUPPORTED_KEY.
const wrongKey = "The selected private key format is not supported for GitHub Apps. <br><br>Please use an RSA private key in PEM format (BEGIN RSA PRIVATE KEY). <br><br>OpenSSH format keys (BEGIN OPENSSH PRIVATE KEY) are not supported."

// unreadable is the text of OpenSSL 3, which PHP shows.
const unreadable = "It was not possible to parse your key, reason:\n* error:1E08010C:DECODER routines::unsupported"

func unreadableKey(err error) bool {
	return err != nil && strings.Contains(err.Error(), "private key of this GitHub App is not valid")
}

func answerGithub(c *webauth.Context, err error) (*webauth.Response, error) {
	if unreadableKey(err) {
		return c.JSON(http.StatusOK, inertia.P("toast", webform.ToastJSON("error", wrongKey)))
	}
	return answerProvider(c, err)
}

// ownGithub reads an app that the user can change.
func ownGithub(c *webauth.Context) (app *apiwrite.Record, err error) {
	err = github.change(c, func(_ *apiwrite.Unit, record *apiwrite.Record) error {
		app = record
		return nil
	})
	return app, err
}

func checkGithubPermissions(c *webauth.Context) (*webauth.Response, error) {
	app, err := ownGithub(c)
	if err != nil {
		return answerSource(c, err)
	}
	missing := []string{}
	for _, field := range []struct{ column, label string }{{"app_id", "App ID"}, {"private_key_id", "Private Key"}} {
		if !apiwrite.Bool(app.Get(field.column)) {
			missing = append(missing, field.label)
		}
	}
	if len(missing) > 0 {
		return answerToast(c, "error", "Cannot fetch permissions. Please set the following required fields first: "+strings.Join(missing, ", "))
	}
	// The name is only a label: a failure does not stop the check.
	_, _ = syncGithubName(c, app, app.Get("app_id"), app.Get("private_key_id"))
	if err := basic.RefreshGithubPermissions(c, Jobs(c), app.ID()); err != nil {
		return answerGithub(c, err)
	}
	return answerToast(c, "success", "Github App permissions updated.")
}

func testGithub(c *webauth.Context) (*webauth.Response, error) {
	app, err := ownGithub(c)
	if err != nil {
		return answerSource(c, err)
	}
	if !githubConnected(app) {
		return answerToast(c, "error", "GitHub App is not fully set up. Please complete installation first.")
	}
	if app.Get("private_key_id") == nil {
		return answerToast(c, "error", "Private Key not found. Please select a valid private key.")
	}
	git := client(c)
	source, err := git.Github(c, app.ID())
	if err != nil {
		return nil, err
	}
	name, refused, err := git.AppName(c, source)
	switch {
	case err != nil:
		return answerGithub(c, err)
	case refused != "":
		return answerToast(c, "error", "Connection failed: "+refused)
	}
	return answerToast(c, "success", "Connection successful! Authenticated as GitHub App: "+name)
}

// syncGithubName is syncGithubAppName(): the app and its key get the name that GitHub knows. The app also gets the given ID
// and key.
func syncGithubName(c *webauth.Context, app *apiwrite.Record, appID, keyID any) (string, error) {
	var sealed string
	err := c.App.DB.QueryRowContext(c, `SELECT private_key FROM private_keys WHERE id=$1 AND team_id=$2`, keyID, app.Raw("team_id")).Scan(&sealed)
	if err != nil {
		return "", err
	}
	pem, err := cryptreader.String(c.App.Crypt, sealed)
	if err != nil {
		return "", errors.New("The payload is invalid.")
	}
	token, err := gitsource.SignGithubJWT(pem, apiwrite.String(appID), c.App.Now())
	if err != nil {
		return "", errors.New(unreadable)
	}
	slug, err := client(c).AppSlug(c, app.Text("api_url"), token)
	if err != nil || !filled(slug) {
		return "", err
	}
	return slug, c.Write(func(u *apiwrite.Unit) error {
		app, err := u.Load("github_app", "id=$1", app.ID())
		if err != nil || app == nil {
			return errors.Join(err, webauth.NotFound)
		}
		if err := app.Fill(apiwrite.M("app_id", appID, "private_key_id", keyID, "name", slug)); err != nil {
			return err
		}
		if err := u.Save(app); err != nil {
			return err
		}
		key, err := u.Load("private_key", "id=$1 AND team_id=$2", keyID, app.Raw("team_id"))
		if err != nil || key == nil {
			return err
		}
		if err := key.Set("name", "github-app-"+slug); err != nil {
			return err
		}
		return u.Save(key)
	})
}

func syncGithub(c *webauth.Context) (*webauth.Response, error) {
	var app *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		app, err = github.source(c, u)
		return err
	})
	if err != nil {
		return nil, err
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("appId", "nullable|integer"), apiwrite.F("privateKeyId", "nullable|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !managesSource(c, app) {
		return answerSource(c, webauth.Forbidden)
	}
	appID, keyID := apiwrite.Int(form.Get("appId")), apiwrite.Int(form.Get("privateKeyId"))
	answer := func(kind, text string, name any) (*webauth.Response, error) {
		return c.JSON(http.StatusOK, inertia.P("toast", webform.ToastJSON(kind, text), "name", name))
	}
	if appID == 0 {
		return answer("error", "App ID is required before synchronizing the GitHub App name.", nil)
	}
	var known bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM private_keys WHERE id=$1 AND team_id=$2)`, keyID, app.Raw("team_id")).Scan(&known); err != nil {
		return nil, err
	}
	if !known {
		return answer("error", "No private key found for this GitHub App.", nil)
	}
	slug, err := syncGithubName(c, app, appID, keyID)
	switch {
	case err != nil:
		return answerProvider(c, err)
	case slug == "":
		return answer("info", "Could not find App Name (slug) in GitHub response.", nil)
	}
	return answer("success", "GitHub App name and private key name synchronized successfully.", apiwriteapps.Kebab(slug))
}

// registerManually gives the app placeholder IDs, so that the page shows the form.
func registerManually(c *webauth.Context) (*webauth.Response, error) {
	err := github.change(c, func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := app.Fill(apiwrite.M("app_id", int64(1234567890), "installation_id", int64(1234567890))); err != nil {
			return err
		}
		return u.Save(app)
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", github.path(c, "show", c.Params["github_app_uuid"]), "toast", toast("success", "Github App updated. You can now configure the details.")))
}
