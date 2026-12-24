package apiwritecreds

import (
	"crypto/rand"
	"strings"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

var gitlabFields = []string{"name", "html_url", "api_url", "custom_user", "custom_port", "group_name", "client_id",
	"client_secret", "webhook_token", "redirect_uri", "is_system_wide"}

func gitlabAPIURL(html string) string { return strings.TrimRight(html, "/") + "/api/v4" }

func randomToken(length int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, 0, length)
	for len(out) < length {
		var chunk [64]byte
		_, _ = rand.Read(chunk[:]) // It never fails.
		for _, b := range chunk {
			// A larger byte would make the first letters more likely.
			if int(b) < 256-256%len(letters) && len(out) < length {
				out = append(out, letters[int(b)%len(letters)])
			}
		}
	}
	return string(out)
}

// CreateGitlab is GitlabController::create_gitlab_app().
func CreateGitlab(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	f, safe := apiwrite.F, c.SafeWebhookURL(outbound.Rule{})
	errs := in.Validate(apiwrite.APIMessages(nil),
		f("name", "required|string|max:255"),
		f("html_url", "required", "string", "url", safe),
		f("api_url", "nullable", "string", "url", safe),
		f("custom_user", "nullable|string|max:255"),
		f("custom_port", "nullable|integer|min:1|max:65535"),
		f("group_name", "nullable|string|max:255"),
		f("client_id", "nullable|string|max:255"),
		f("client_secret", "nullable|string"),
		f("webhook_token", "nullable|string"),
		f("redirect_uri", "nullable", "string", "url"),
		f("is_system_wide", "boolean"),
	).Extra(in, gitlabFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	shared := in.Boolean("is_system_wide", false)
	if !c.Cloud && shared {
		if err := authorizeSystem(c); err != nil {
			return nil, err
		}
	}
	html := strings.TrimRight(in.Text("html_url"), "/")
	api := gitlabAPIURL(html)
	if in.Filled("api_url") {
		api = strings.TrimRight(in.Text("api_url"), "/")
	}
	webhook := in.Get("webhook_token")
	if !apiwrite.Bool(webhook) {
		webhook = randomToken(32)
	}
	fields := apiwrite.M(
		"name", in.Get("name"), "html_url", html, "api_url", api,
		"custom_user", inputOr(in, "custom_user", "git"), "custom_port", inputOr(in, "custom_port", int64(22)),
		"group_name", in.Get("group_name"), "client_id", in.Get("client_id"), "client_secret", in.Get("client_secret"),
		"webhook_token", webhook, "redirect_uri", in.Get("redirect_uri"), "is_public", false, "team_id", c.P.TeamID,
	)
	if !c.Cloud {
		fields.Set("is_system_wide", shared)
	}
	app, err := c.Create("gitlab_app", fields)
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.gitlab_app.created", sourceContext(c, "gitlab_app", app)); err != nil {
		return nil, err
	}
	body, err := gitlabArray(c, app)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, body)
}

// gitlabArray is removeSensitiveData($gitlabApp->fresh()).
func gitlabArray(c *apiwrite.Call, app *apiwrite.Record) (*apiwrite.Map, error) {
	if err := c.Refresh(app); err != nil {
		return nil, err
	}
	if !c.P.Sensitive {
		return serialize(app, app.Model.Hidden...), nil
	}
	out := serialize(app, "app_secret")
	out.Set("webhook_token", apiwrite.GitlabWebhookToken(c.Unit, app.Raw("webhook_token")))
	return out, nil
}

// UpdateGitlab is GitlabController::update_gitlab_app().
func UpdateGitlab(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := findSource(c, "gitlab_app", "gitlab_app_id", "GitLab app")
	if err != nil {
		return nil, err
	}
	if err := authorizeSource(c, app); err != nil {
		return nil, err
	}
	all, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := gitlabFields
	if c.Cloud {
		allowed = without(allowed, "is_system_wide")
	}
	in := only(all, allowed)
	safe := c.SafeWebhookURL(outbound.Rule{})
	// The nullable fields are also validated, and saved, when they are null.
	rules := map[string][]any{
		"name": {"string|max:255"}, "html_url": {"url", safe}, "api_url": {"url", safe},
		"custom_user": {"string|max:255"}, "custom_port": {"integer|min:1|max:65535"},
		"group_name": {"nullable|string|max:255"}, "client_id": {"nullable|string|max:255"}, "client_secret": {"nullable|string"},
		"webhook_token": {"nullable|string"}, "redirect_uri": {"nullable|url"}, "is_system_wide": {"boolean"},
	}
	var set []apiwrite.FieldRules
	for _, field := range allowed {
		if in.Get(field) != nil {
			set = append(set, apiwrite.F(field, rules[field]...))
		}
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), set...); errs.Any() {
		return nil, validationError(errs)
	}
	if in.Boolean("is_system_wide", false) && !apiwrite.Bool(app.Raw("is_system_wide")) {
		if err := authorizeSystem(c); err != nil {
			return nil, err
		}
	}
	if in.Get("html_url") != nil {
		html := strings.TrimRight(in.Text("html_url"), "/")
		in.Set("html_url", html)
		if !in.Filled("api_url") {
			in.Set("api_url", gitlabAPIURL(html))
		}
	}
	if in.Get("api_url") != nil {
		in.Set("api_url", strings.TrimRight(in.Text("api_url"), "/"))
	}
	if err := app.Fill(in.Map); err != nil {
		return nil, err
	}
	if err := c.Save(app); err != nil {
		return nil, err
	}
	context := sourceContext(c, "gitlab_app", app)
	context.Set("changed_fields", without(in.Keys(), "client_secret", "webhook_token"))
	if err := c.Audit("api.gitlab_app.updated", context); err != nil {
		return nil, err
	}
	body, err := gitlabArray(c, app)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "GitLab app updated successfully", "data", body))
}

// DeleteGitlab is GitlabController::delete_gitlab_app().
func DeleteGitlab(c *apiwrite.Call) (*apiwrite.Response, error) {
	return deleteSource(c, "gitlab_app", "GitLab app")
}
