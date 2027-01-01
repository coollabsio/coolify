package sources

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/jobs/basic"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

// resume sends the user back to the page of the new resource that started the setup of the app.
func resume(c *webauth.Context, app *models.GithubApp) *webauth.Response {
	from := c.Session.Get("from")
	if !apiwrite.Bool(app.InstallationID) || len(from.Items()) == 0 {
		return nil
	}
	c.Session.Forget("from")
	if id, ok := from.Get("source_id").Integer(); !ok || id != app.ID {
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
			target, separator = target+separator+name+"="+phpvalue.RawURLEncode(text), "&"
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

// GithubPage serves a tab of the page of a GitHub App.
func GithubPage(tab string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) { return githubPage(c, tab) }
}

func githubPage(c *webauth.Context, tab string) (*webauth.Response, error) {
	var source *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		source, err = Github.source(c, u)
		return err
	})
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.GithubApp](source)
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
	updates, name, page := manages(c, app.IsSystemWide, app.TeamID), app.Name, app.HTMLURL
	shown, uuid, registered := application.Kebab(name), app.UUID, app.AppID != nil
	settings := gitsource.SettingsURL(page, phpvalue.OrEmpty(app.Organization), shown) + "/permissions"
	var installation, rename, derived any
	if updates {
		state, err := githubState(c, app, "install")
		if err != nil {
			return nil, err
		}
		installation, rename = gitsource.InstallURL(app, shown, state), gitsource.SettingsURL(page, phpvalue.OrEmpty(app.Organization), name)
	}
	if api, err := gitsource.GithubAPIURL(page); err == nil {
		derived = api
	}
	title := name
	if !apiwrite.Bool(title) {
		title = "GitHub App"
	}
	props := inertia.P("title", title+" | Sources | Coolify", "activeTab", tab, "isRegistered", registered,
		"githubApp", inertia.P("uuid", uuid, "name", name, "displayName", shown, "derivedApiUrl", derived, "organization", app.Organization,
			"isInstalled", app.InstallationID != nil, "isConnected", githubConnected(app)),
		"can", inertia.P("update", updates, "delete", updates, "create", c.Team.Admin(), "makeSystemWide", c.User.InstanceAdmin()), "isCloud", c.Cloud(),
		"urls", inertia.P("save", Github.path(c, "save", uuid), "checkPermissions", Github.path(c, "check-permissions", uuid), "testConnection", Github.path(c, "test-connection", uuid),
			"syncName", Github.path(c, "sync-name", uuid), "manual", Github.path(c, "manual", uuid), "delete", Github.path(c, "delete", uuid), "settings", c.Path("settings.index"),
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
		uses, err := Github.usesOf(c, app.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range uses {
			applications = append(applications, inertia.P("project", a.project, "environment", a.environment, "name", a.name, "type", "Application", "href", a.link(c)))
		}
	}
	return c.Render("Source/Github", append(props, inertia.P("menu", menu, "searchItems", search,
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Sources", "backTitle", "Back to Integrations", "name", title)},
		"form", githubForm(c, app, updates, shown), "installationAccount", app.InstallationAccount, "privateKeys", keys,
		"permissions", githubPermissions(app), "applications", applications)...))
}

func githubForm(c *webauth.Context, app *models.GithubApp, updates bool, name string) inertia.Props {
	// An unreadable secret is null.
	secret := func(value *models.Secret) any {
		if !updates || value == nil {
			return nil
		}
		text, err := value.Open(c.App.Crypt)
		if err != nil {
			return nil
		}
		return text
	}
	return inertia.P("name", name, "organization", app.Organization, "apiUrl", app.APIURL, "htmlUrl", app.HTMLURL, "customUser", app.CustomUser,
		"customPort", app.CustomPort, "appId", app.AppID, "installationId", app.InstallationID, "clientId", app.ClientID,
		"clientSecret", secret(app.ClientSecret), "webhookSecret", secret(app.WebhookSecret), "isSystemWide", app.IsSystemWide, "privateKeyId", app.PrivateKeyID)
}

func githubPermissions(app *models.GithubApp) inertia.Props {
	events := []string{}
	for _, event := range phpvalue.Items(app.WebhookEvents.Decode()) {
		events = append(events, apiwrite.String(event))
	}
	deployments, runners := []string{}, []string{}
	if phpvalue.OrEmpty(app.Deployments) != "write" {
		deployments = append(deployments, `Repository permission "Deployments": write`)
	}
	if !apiwrite.Filled(app.Organization) {
		runners = append(runners, "An organization (runners are registered at organization level)")
	}
	if phpvalue.OrEmpty(app.OrganizationSelfHostedRunners) != "write" {
		runners = append(runners, `Organization permission "Self-hosted runners": write`)
	}
	if actions := phpvalue.OrEmpty(app.Actions); actions != "read" && actions != "write" {
		runners = append(runners, `Repository permission "Actions": read`)
	}
	if !slices.Contains(events, "workflow_job") {
		runners = append(runners, `Webhook event "Workflow job"`)
	}
	return inertia.P("contents", app.Contents, "metadata", app.Metadata, "pullRequests", app.PullRequests, "deployments", app.Deployments,
		"organizationSelfHostedRunners", app.OrganizationSelfHostedRunners, "actions", app.Actions, "webhookEvents", strings.Join(events, ", "),
		"missingDeploymentRequirements", deployments, "missingRunnerRequirements", runners)
}

// githubRegistration is the step of an app that GitHub does not know yet.
func githubRegistration(c *webauth.Context, app *models.GithubApp, updates bool, shown string) (inertia.Props, error) {
	addresses, err := readEndpoints(c, true)
	if err != nil {
		return nil, err
	}
	organization, form := app.Organization, c.Form()
	var manifest, hook any
	if updates {
		state, err := githubState(c, app, "manifest")
		if err != nil {
			return nil, err
		}
		if address := config.Get().ServeoURL; address != "" {
			hook = address
		}
		manifest = inertia.P("name", shown, "organization", organization, "htmlUrl", app.HTMLURL, "state", state, "isDev", c.App.Env == "local", "devWebhook", hook)
	}
	return inertia.P("showEndpointChoice", choosesEndpoint(c), "endpointOptions", endpointOptions(addresses.all()), "webhookEndpoint", addresses.first(c), "hasPublicWebhookEndpoint", addresses.public(),
		"previewDeploymentPermissions", !form.Has("previews") || webaction.Truthy(form.Get("previews")), "deploymentStatusPermissions", !form.Has("deployments") || webaction.Truthy(form.Get("deployments")),
		"githubRunners", apiwrite.Filled(organization) && webaction.Truthy(form.Get("runners")),
		"hasOrganization", apiwrite.Filled(organization), "manifest", manifest), nil
}

func UpdateGithub(c *webauth.Context) (*webauth.Response, error) {
	form, values := c.Form(), apiwrite.Input{Map: apiwrite.M()}
	for _, field := range []string{"name", "organization", "apiUrl", "htmlUrl", "customUser", "clientId", "clientSecret", "webhookSecret"} {
		values.Set(field, textValue(form, field))
	}
	for _, field := range []string{"customPort", "appId", "installationId", "privateKeyId"} {
		values.Set(field, intValue(form, field))
	}
	values.Set("isSystemWide", boolValue(form, "isSystemWide"))
	organization, err := gitsource.NormalizeOrganization(values.Get("organization"))
	if err != nil {
		return nil, err
	}
	values.Set("organization", organization)
	if apiwrite.Blank(values.Get("apiUrl")) {
		values.Set("apiUrl", Github.apiURL(values.Text("htmlUrl")))
	}
	var invalid *apiwrite.Errors
	err = Github.change(c, func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := sharesSource(c, app, values); err != nil {
			return err
		}
		f, safe := apiwrite.F, gitURL(c)
		invalid = values.Validate(nil, f("name", "required|string"), f("organization", "nullable", "string", organizationRule), f("apiUrl", "required", "string", "url", safe),
			f("htmlUrl", "required", "string", "url", safe), f("customUser", "required|string"), f("customPort", "required|integer"), f("appId", "nullable|integer"),
			f("installationId", "nullable|integer"), f("clientId", "nullable|string"), f("clientSecret", "nullable|string"), f("webhookSecret", "nullable|string"),
			f("isSystemWide", "required|boolean"), f("privateKeyId", "nullable", "integer", teamKeyRule(u, apiwrite.Int(app.Raw("team_id")))))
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
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", webaction.FirstMessages(invalid)))
	}
	return webshell.AnswerToast(c, webshell.Toast("success", "Github App updated."))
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
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("error", wrongKey)))
	}
	return answerProvider(c, err)
}

// ownGithub reads an app that the user can change.
func ownGithub(c *webauth.Context) (app *models.GithubApp, err error) {
	err = Github.change(c, func(_ *apiwrite.Unit, source *apiwrite.Record) (err error) {
		app, err = models.Of[models.GithubApp](source)
		return err
	})
	return app, err
}

func CheckGithubPermissions(c *webauth.Context) (*webauth.Response, error) {
	app, err := ownGithub(c)
	if err != nil {
		return answerSource(c, err)
	}
	missing := []string{}
	for _, field := range []struct {
		value *int64
		label string
	}{{app.AppID, "App ID"}, {app.PrivateKeyID, "Private Key"}} {
		if !apiwrite.Bool(field.value) {
			missing = append(missing, field.label)
		}
	}
	if len(missing) > 0 {
		return webshell.AnswerToast(c, webshell.Toast("error", "Cannot fetch permissions. Please set the following required fields first: "+strings.Join(missing, ", ")))
	}
	// The name is only a label: a failure does not stop the check.
	_, _ = syncGithubName(c, app, *app.AppID, *app.PrivateKeyID)
	if err := basic.RefreshGithubPermissions(c, webshell.Jobs(c), app.ID); err != nil {
		return answerGithub(c, err)
	}
	return webshell.AnswerToast(c, webshell.Toast("success", "Github App permissions updated."))
}

func TestGithubConnection(c *webauth.Context) (*webauth.Response, error) {
	app, err := ownGithub(c)
	if err != nil {
		return answerSource(c, err)
	}
	if !githubConnected(app) {
		return webshell.AnswerToast(c, webshell.Toast("error", "GitHub App is not fully set up. Please complete installation first."))
	}
	if app.PrivateKeyID == nil {
		return webshell.AnswerToast(c, webshell.Toast("error", "Private Key not found. Please select a valid private key."))
	}
	git := client(c)
	source, err := git.Github(c, app.ID)
	if err != nil {
		return nil, err
	}
	name, refused, err := git.AppName(c, source)
	switch {
	case err != nil:
		return answerGithub(c, err)
	case refused != "":
		return webshell.AnswerToast(c, webshell.Toast("error", "Connection failed: "+refused))
	}
	return webshell.AnswerToast(c, webshell.Toast("success", "Connection successful! Authenticated as GitHub App: "+name))
}

// syncGithubName is syncGithubAppName(): the app and its key get the name that GitHub knows. The app also gets the given ID
// and key.
func syncGithubName(c *webauth.Context, app *models.GithubApp, appID, keyID int64) (string, error) {
	var sealed string
	err := c.App.DB.QueryRowContext(c, `SELECT private_key FROM private_keys WHERE id=$1 AND team_id=$2`, keyID, app.TeamID).Scan(&sealed)
	if err != nil {
		return "", err
	}
	pem, err := cryptreader.String(c.App.Crypt, sealed)
	if err != nil {
		return "", errors.New("The payload is invalid.")
	}
	token, err := gitsource.SignGithubJWT(pem, strconv.FormatInt(appID, 10), c.App.Now())
	if err != nil {
		return "", errors.New(unreadable)
	}
	slug, err := client(c).AppSlug(c, app.APIURL, token)
	if err != nil || !apiwrite.Filled(slug) {
		return "", err
	}
	return slug, c.Write(func(u *apiwrite.Unit) error {
		app, err := models.Load[models.GithubApp](u.Ctx, "id=$1", app.ID)
		if err != nil || app == nil {
			return errors.Join(err, webauth.NotFound)
		}
		if err := models.Update(u.Ctx, app, apiwrite.M("app_id", appID, "private_key_id", keyID, "name", slug)); err != nil {
			return err
		}
		key, err := models.LoadOwned[models.PrivateKey](u.Ctx, app.TeamID, "id=$2", keyID)
		if err != nil || key == nil {
			return err
		}
		return models.Update(u.Ctx, key, apiwrite.M("name", "github-app-"+slug))
	})
}

func SyncGithubName(c *webauth.Context) (*webauth.Response, error) {
	var app *models.GithubApp
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		app, err = githubApp(c, u)
		return err
	})
	if err != nil {
		return nil, err
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("appId", "nullable|integer"), apiwrite.F("privateKeyId", "nullable|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !manages(c, app.IsSystemWide, app.TeamID) {
		return answerSource(c, webauth.Forbidden)
	}
	appID, keyID := apiwrite.Int(form.Get("appId")), apiwrite.Int(form.Get("privateKeyId"))
	answer := func(kind, text string, name any) (*webauth.Response, error) {
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast(kind, text), "name", name))
	}
	if appID == 0 {
		return answer("error", "App ID is required before synchronizing the GitHub App name.", nil)
	}
	known, err := models.ExistsOwned[models.PrivateKey](c, app.TeamID, "id=$2", keyID)
	if err != nil {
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
	return answer("success", "GitHub App name and private key name synchronized successfully.", application.Kebab(slug))
}

// RegisterGithubManually gives the app placeholder IDs, so that the page shows the form.
func RegisterGithubManually(c *webauth.Context) (*webauth.Response, error) {
	err := Github.change(c, func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := app.Fill(apiwrite.M("app_id", int64(1234567890), "installation_id", int64(1234567890))); err != nil {
			return err
		}
		return u.Save(app)
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", Github.path(c, "show", c.Params["github_app_uuid"]), "toast", webshell.Toast("success", "Github App updated. You can now configure the details.")))
}
