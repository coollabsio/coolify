package webaccount

import (
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/webauth"
)

func registerOAuthSources(app *webauth.App) {
	for _, p := range providers[1:] {
		app.Handle("source."+p.kind+".show", p.page)
		app.Handle("source."+p.kind+".save", p.saveForm)
		app.Handle("source."+p.kind+".system-wide", p.saveSystemWide)
		app.Handle("source."+p.kind+".redirect-uri", p.saveRedirectURI)
		app.Handle("source."+p.kind+".test-connection", p.test)
		app.Handle("source."+p.kind+".delete", p.deleteSource)
	}
}

func (p provider) callback() string { return "/webhooks/source/" + p.kind + "/redirect" }

// redirectURI is the callback URL below the custom or the selected endpoint.
func (p provider) redirectURI(form apiwrite.Input) string {
	base, _ := form.Get("webhook_endpoint").(string)
	if base == "" {
		base = webauth.Setting("APP_URL", "http://localhost")
	}
	if custom, _ := form.Get("custom_webhook_endpoint").(string); filled(custom) && truthy(form.Get("use_custom_webhook_endpoint")) {
		base = custom
	}
	if base = strings.TrimRight(base, "/"); base == "" {
		return ""
	}
	return base + p.callback()
}

func (p provider) page(c *webauth.Context) (*webauth.Response, error) {
	var source *apiwrite.Record
	var hookToken any
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		if source, err = p.source(c, u); err == nil && p.kind == "gitlab" {
			hookToken, err = u.Attribute(source, "webhook_token")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	updates, uuid := managesSource(c, source), source.UUID()
	flashSessionMessages(c)
	addresses, err := readEndpoints(c, p.kind == "gitlab")
	if err != nil {
		return nil, err
	}
	known, endpoint, custom := addresses.all(), addresses.first(), ""
	if saved := source.Text("redirect_uri"); filled(saved) {
		base, _, _ := strings.Cut(saved, p.callback())
		base = strings.TrimRight(base, "/")
		if slices.ContainsFunc(known, func(address string) bool { return strings.TrimRight(address, "/") == base }) {
			endpoint = base
		} else if filled(base) {
			custom = base
		}
	}
	selected := apiwrite.M("webhook_endpoint", endpoint, "use_custom_webhook_endpoint", custom != "", "custom_webhook_endpoint", custom)
	var secret any
	if updates {
		secret = source.Get("client_secret")
	}
	form := inertia.P("name", source.Get("name"), "apiUrl", source.Get("api_url"), "htmlUrl", source.Get("html_url"), "customUser", source.Get("custom_user"), "customPort", source.Get("custom_port"),
		"clientId", source.Get("client_id"), "clientSecretInput", secret, "isSystemWide", apiwrite.Bool(source.Get("is_system_wide")), "privateKeyId", source.Get("private_key_id"))
	if p.kind == "gitlab" {
		if !updates {
			hookToken = nil
		}
		form = append(form, inertia.P("webhookToken", hookToken, "groupName", source.Get("group_name"))...)
	} else {
		if updates {
			hookToken = source.Get("webhook_secret")
		}
		form = append(form, inertia.P("webhookSecret", hookToken, "organization", source.Get("organization"))...)
	}
	state, err := setupState(c, p.kind+"-app-oauth-state", p.kind+"_app_id", source.ID(), "team_id", c.Team.ID)
	if err != nil {
		return nil, err
	}
	keys, err := teamKeys(c)
	if err != nil {
		return nil, err
	}
	uses, err := usesOf(c, source)
	if err != nil {
		return nil, err
	}
	applications := []inertia.Props{}
	for _, a := range uses {
		applications = append(applications, inertia.P("project", a.project, "environment", a.environment, "name", a.name, "repository", a.repository+":"+a.branch, "href", a.link(c)))
	}
	title := source.Text("name")
	if !notEmpty(title) {
		title = p.label
	}
	choices := []string{}
	for _, address := range known {
		if !slices.Contains(choices, address) {
			choices = append(choices, address)
		}
	}
	return c.Render("Source/GitOAuth", inertia.P("title", title+" | Sources | Coolify", "kind", p.kind,
		"source", inertia.P("uuid", uuid, "name", source.Text("name"), "isConnected", oauthConnected(source), "hasClientSecret", filled(source.Get("client_secret"))),
		"form", form, "endpoint", inertia.P("webhook_endpoint", endpoint, "use_custom_webhook_endpoint", custom != "", "custom_webhook_endpoint", custom),
		"endpointOptions", endpointOptions(choices), "redirectUri", p.redirectURI(apiwrite.Input{Map: selected}), "oauthState", state,
		"can", inertia.P("view", true, "update", updates, "delete", updates, "makeSystemWide", c.User.InstanceAdmin()), "isCloud", false, "showEndpointChoice", true,
		"privateKeys", keys, "applications", applications,
		"urls", inertia.P("save", p.path(c, "save", uuid), "systemWide", p.path(c, "system-wide", uuid), "redirectUri", p.path(c, "redirect-uri", uuid),
			"testConnection", p.path(c, "test-connection", uuid), "delete", p.path(c, "delete", uuid))))
}

func (p provider) saveForm(c *webauth.Context) (*webauth.Response, error) {
	form, values := c.Form(), apiwrite.Input{Map: apiwrite.M()}
	secret, owner := "webhookToken", "groupName"
	if p.kind == "gitea" {
		secret, owner = "webhookSecret", "organization"
	}
	for _, field := range []string{"name", "apiUrl", "htmlUrl", "customUser", "clientId", "clientSecretInput", secret, owner} {
		values.Set(field, textValue(form, field))
	}
	for _, field := range []string{"customPort", "privateKeyId"} {
		values.Set(field, intValue(form, field))
	}
	for _, field := range []string{"isSystemWide", "use_custom_webhook_endpoint"} {
		values.Set(field, boolValue(form, field))
	}
	for _, field := range []string{"webhook_endpoint", "custom_webhook_endpoint"} {
		values.Set(field, apiwrite.String(textValue(form, field)))
	}
	err := p.change(c, func(u *apiwrite.Unit, source *apiwrite.Record) error {
		if err := sharesSource(c, source, values); err != nil {
			return err
		}
		f, safe := apiwrite.F, gitURL(c)
		if errs := values.Validate(nil, f("name", "required|string"), f("apiUrl", "required", "string", "url", safe), f("htmlUrl", "required", "string", "url", safe),
			f("customUser", "required|string"), f("customPort", "required|integer"), f("clientId", "nullable|string"), f("clientSecretInput", "nullable|string"), f(secret, "nullable|string"),
			f(owner, "nullable|string"), f("isSystemWide", "required|boolean"), f("privateKeyId", "nullable", "integer", teamKeyRule(u, source.Raw("team_id"))),
			f("webhook_endpoint", "required|string|url"), f("custom_webhook_endpoint", "nullable|string|url"), f("use_custom_webhook_endpoint", "required|boolean")); errs.Any() {
			return webauth.Errors(errs)
		}
		values.Set("htmlUrl", strings.TrimRight(values.Text("htmlUrl"), "/"))
		values.Set("redirectUri", p.redirectURI(values))
		pairs := []string{"name", "name", "api_url", "apiUrl", "html_url", "htmlUrl", "custom_user", "customUser", "custom_port", "customPort", "client_id", "clientId"}
		// An empty secret keeps the saved one.
		if notEmpty(values.Get("clientSecretInput")) {
			pairs = append(pairs, "client_secret", "clientSecretInput")
		}
		if notEmpty(values.Get(secret)) {
			pairs = append(pairs, map[string]string{"gitlab": "webhook_token", "gitea": "webhook_secret"}[p.kind], secret)
		}
		return saveSource(u, source, values, append(pairs, p.owner, owner, "is_system_wide", "isSystemWide", "private_key_id", "privateKeyId", "redirect_uri", "redirectUri")...)
	})
	if err != nil {
		return answerSource(c, err)
	}
	return answerToast(c, "success", p.label+" updated.")
}

// saveSystemWide saves only the checkbox for GitLab and the whole form for Gitea.
func (p provider) saveSystemWide(c *webauth.Context) (*webauth.Response, error) {
	if p.kind == "gitea" {
		return p.saveForm(c)
	}
	on, unported := boolValue(c.Form(), "isSystemWide"), false
	err := p.change(c, func(u *apiwrite.Unit, source *apiwrite.Record) error {
		if unported = on == nil; unported {
			return nil
		}
		if apiwrite.Bool(on) && !apiwrite.Bool(source.Get("is_system_wide")) && !c.User.InstanceAdmin() {
			return webauth.Forbidden
		}
		values := apiwrite.Input{Map: apiwrite.M("isSystemWide", on)}
		if errs := values.Validate(nil, apiwrite.F("isSystemWide", "required|boolean")); errs.Any() {
			return webauth.Errors(errs)
		}
		return saveSource(u, source, values, "is_system_wide", "isSystemWide")
	})
	switch {
	case err != nil:
		return answerSource(c, err)
	case unported:
		return webauth.Unported("PHP answers a missing checkbox with a type error"), nil
	}
	return answerToast(c, "success", p.label+" updated.")
}

// saveRedirectURI answers the callback URL of the endpoint and saves it for a user who can update the source.
func (p provider) saveRedirectURI(c *webauth.Context) (*webauth.Response, error) {
	form, address := c.Form(), ""
	err := c.Write(func(u *apiwrite.Unit) error {
		source, err := p.source(c, u)
		if err != nil {
			return err
		}
		if errs := form.Validate(nil, apiwrite.F("webhook_endpoint", "nullable|string|max:2048"), apiwrite.F("use_custom_webhook_endpoint", "nullable|boolean"),
			apiwrite.F("custom_webhook_endpoint", "nullable|string|max:2048")); errs.Any() {
			return webauth.Errors(errs)
		}
		address = p.redirectURI(form)
		if !filled(address) || !managesSource(c, source) || source.Get("redirect_uri") == address {
			return nil
		}
		if err := source.Set("redirect_uri", address); err != nil {
			return err
		}
		return u.Save(source)
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirectUri", address))
}

func (p provider) test(c *webauth.Context) (*webauth.Response, error) {
	var id int64
	if err := p.change(c, func(_ *apiwrite.Unit, source *apiwrite.Record) error {
		id = source.ID()
		return nil
	}); err != nil {
		return nil, err
	}
	git := client(c)
	open := map[string]func() (*gitsource.OAuth, error){
		"gitlab": func() (*gitsource.OAuth, error) { return git.Gitlab(c, id) }, "gitea": func() (*gitsource.OAuth, error) { return git.Gitea(c, id) }}
	source, err := open[p.kind]()
	if err != nil {
		return answerProvider(c, err)
	}
	if !source.Connected() {
		return answerToast(c, "error", p.label+" is not connected. Please complete the OAuth flow first.")
	}
	name, refused, err := git.Username(c, source)
	switch {
	case err != nil:
		return answerProvider(c, err)
	case refused != "":
		return answerToast(c, "error", "Connection failed: "+refused)
	}
	return answerToast(c, "success", "Connection successful! Authenticated as: "+name)
}
