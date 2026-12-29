package settings

import (
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

const registrationPolicy = "disable_registration_when_oauth_enabled"

// oauthFields are the fields of a provider that the form sends.
var oauthFields = []string{
	"enabled", "client_id", "client_secret", "redirect_uri", "tenant", "base_url", "custom_label", "scopes",
	"allow_registration", "auto_join_root_team", "require_email_verified", "use_pkce", "clock_skew_seconds",
}

func isOIDC(oauth *apiwrite.Record) bool { return oauth.Text("provider") == "oidc" }

// oauthProviders are the providers: OpenID Connect first, then by name.
func oauthProviders(u *apiwrite.Unit) ([]*apiwrite.Record, error) {
	list, err := u.List("oauth_setting", "id", "TRUE")
	key := func(oauth *apiwrite.Record) string {
		if isOIDC(oauth) {
			return ""
		}
		return oauth.Text("provider")
	}
	slices.SortStableFunc(list, func(a, b *apiwrite.Record) int { return strings.Compare(key(a), key(b)) })
	return list, err
}

func oauthProvider(list []*apiwrite.Record, name string) *apiwrite.Record {
	for _, oauth := range list {
		if oauth.Text("provider") == name {
			return oauth
		}
	}
	return nil
}

// oauthValues is SaveOauthSetting::toArray().
func oauthValues(u *apiwrite.Unit, oauth *apiwrite.Record) (*apiwrite.Map, error) {
	secret, err := u.OAuthSecret(oauth)
	if err != nil {
		return nil, err
	}
	values := apiwrite.M()
	for _, field := range oauthFields {
		values.Set(field, oauth.Get(field))
	}
	values.Set("client_secret", secret)
	if !phpvalue.Truthy(oauth.Text("scopes")) {
		values.Set("scopes", "openid email profile")
	}
	for field, fallback := range map[string]any{"require_email_verified": true, "use_pkce": true, "clock_skew_seconds": int64(60)} {
		if values.Get(field) == nil {
			values.Set(field, fallback)
		}
	}
	return values, nil
}

func oauthLabel(provider string) string {
	switch provider {
	case "oidc":
		return "OpenID Connect"
	case "gitlab":
		return "GitLab"
	}
	return apiwrite.Headline(provider)
}

func OAuth(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	return showOAuth(c, c.Params["provider"], nil, nil)
}

// showOAuth renders the page. The form fields of the provider in reset take the saved values, those of all providers for "*".
func showOAuth(c *webauth.Context, selected string, fieldErrors inertia.Props, reset any) (*webauth.Response, error) {
	var disabled bool
	providers, chosen := []any{}, any(nil)
	err := read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		list, err := oauthProviders(u)
		if err != nil {
			return err
		}
		if selected != "" {
			chosen = selected
			if oauthProvider(list, selected) == nil {
				return &webauth.Abort{Status: http.StatusNotFound}
			}
		}
		disabled = settings.DisableRegistrationWhenOAuthEnabled
		base := strings.TrimRight(notify.BaseURL(settings), "/")
		for _, oauth := range list {
			values, err := oauthValues(u, oauth)
			if err != nil {
				return err
			}
			name := oauth.Text("provider")
			props := inertia.P("provider", name)
			for _, field := range oauthFields {
				switch field {
				case "client_secret":
				case "clock_skew_seconds":
					props = props.With(field, apiwrite.String(values.Get(field)))
				default:
					props = props.With(field, values.Get(field))
				}
			}
			providers = append(providers, append(props, inertia.P("label", oauthLabel(name), "hasSecret", !apiwrite.Blank(values.Get("client_secret")),
				"defaultRedirectUri", base+c.Path("auth.callback", "provider", name), "iconUrl", c.URL("/svgs/"+name+".svg"),
				"toggleUrl", c.Path("settings.oauth.toggle", "provider", name))...))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	props := inertia.P("title", "Authentication | Coolify", "selectedProvider", chosen, "disableRegistrationWhenOauthEnabled", disabled, "providers", providers,
		"urls", inertia.P("save", c.Path("settings.oauth.save"), "registration", c.Path("settings.oauth.registration")), "resetProvider", reset)
	if len(fieldErrors) > 0 {
		props = props.With("errors", fieldErrors)
	}
	return c.Render("Settings/Oauth", props)
}

// answerOAuth shows the page of the form again, with a toast for a message. A message can have line breaks.
func answerOAuth(c *webauth.Context, kind, message string, fieldErrors inertia.Props, reset any) (*webauth.Response, error) {
	c.ForgetSettings()
	if message != "" {
		webshell.FlashToast(c, webshell.HtmlToast(kind, strings.ReplaceAll(phpvalue.EscapeHTML(message), phpvalue.EscapeHTML("<br/>"), "<br/>")))
	}
	selected, _ := c.Form().Get("selectedProvider").(string)
	if err := keepOAuthURL(c, selected); err != nil {
		return nil, err
	}
	return showOAuth(c, selected, fieldErrors, reset)
}

// keepOAuthURL gives the page of a form its URL.
func keepOAuthURL(c *webauth.Context, selected string) error {
	path := c.Path("settings.oauth")
	if selected != "" {
		err := c.Write(func(u *apiwrite.Unit) error {
			list, err := oauthProviders(u)
			if oauthProvider(list, selected) != nil {
				path = c.Path("settings.oauth.provider", "provider", selected)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	c.RenderAs(path)
	return nil
}

// oauthInput are the submitted fields of a provider. Fields that the form did not send, such as the client secret, keep the saved value.
func oauthInput(c *webauth.Context, u *apiwrite.Unit, oauth *apiwrite.Record) (*apiwrite.Map, error) {
	data, err := oauthValues(u, oauth)
	if err != nil {
		return nil, err
	}
	all, _ := c.Form().Get("oauth_settings_map").(*apiwrite.Map)
	if all == nil {
		return data, nil
	}
	submitted, _ := all.Get(oauth.Text("provider")).(*apiwrite.Map)
	if submitted == nil {
		return data, nil
	}
	for _, field := range oauthFields {
		if submitted.Has(field) {
			data.Set(field, submitted.Get(field))
		}
	}
	return data, nil
}

func oauthRules(c *webauth.Context, provider string) []apiwrite.FieldRules {
	prefix := "oauth_settings_map." + provider + "."
	// Another path does not finish the login, and shows no error.
	callback := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		expected := c.Path("auth.callback", "provider", provider)
		address, _ := phpvalue.ParseURL(apiwrite.String(value))
		if strings.TrimRight(address.Path, "/") != expected {
			return []string{"The redirect URI must end with " + expected + "."}
		}
		return nil
	})
	f := func(field string, rules ...any) apiwrite.FieldRules { return apiwrite.F(prefix+field, rules...) }
	return []apiwrite.FieldRules{
		f("enabled", "required|boolean"), f("client_id", "nullable|string"), f("client_secret", "nullable|string"),
		f("redirect_uri", "nullable|string|max:2048|url:http,https", callback), f("tenant", "nullable|string"), f("base_url", "nullable|string|max:2048|url:http,https"),
		f("custom_label", "nullable|string|max:255"), f("scopes", "nullable|string|max:1000"), f("allow_registration", "boolean"), f("auto_join_root_team", "boolean"),
		f("require_email_verified", "boolean"), f("use_pkce", "boolean"), f("clock_skew_seconds", "nullable|integer|min:0|max:600"),
	}
}

func fillOAuth(oauth *apiwrite.Record, data *apiwrite.Map) error {
	or := func(field string, fallback any) any {
		if value := data.Get(field); value != nil {
			return value
		}
		return fallback
	}
	text := func(field string) any {
		if value := phpvalue.Trim(apiwrite.String(data.Get(field))); value != "" {
			return value
		}
		return nil
	}
	for _, field := range oauthFields {
		value := data.Get(field)
		switch field {
		case "enabled", "allow_registration", "auto_join_root_team":
			value = apiwrite.Bool(value)
		case "require_email_verified", "use_pkce":
			value = apiwrite.Bool(or(field, true))
		case "redirect_uri", "base_url":
			value = text(field)
		case "clock_skew_seconds":
			value = apiwrite.Int(or(field, int64(60)))
		}
		if err := oauth.Set(field, value); err != nil {
			return err
		}
	}
	return nil
}

func couldBeEnabled(oauth *apiwrite.Record, data *apiwrite.Map) bool {
	needed := []any{oauth.Get("client_id"), data.Get("client_secret")}
	switch oauth.Text("provider") {
	case "azure":
		needed = append(needed, oauth.Get("tenant"))
	case "authentik", "clerk", "oidc":
		needed = append(needed, oauth.Get("base_url"))
	}
	return !slices.ContainsFunc(needed, apiwrite.Blank) && data.Get("client_secret") != "0"
}

// hasOpenID tells whether scopeList() has openid, or the provider does not need it.
func hasOpenID(oauth *apiwrite.Record) bool {
	scopes := strings.FieldsFunc(oauth.Text("scopes"), func(r rune) bool { return strings.ContainsRune(", \t\n\r\x00\x0B", r) })
	return !isOIDC(oauth) || len(scopes) == 0 || oauth.Text("scopes") == "0" || slices.Contains(scopes, "openid")
}

func oauthProblem(oauth *apiwrite.Record, data *apiwrite.Map) string {
	switch {
	case !couldBeEnabled(oauth, data):
		return "OAuth settings are not complete for " + oauth.Text("provider") + ".<br/>Please fill in all required fields."
	case !hasOpenID(oauth):
		return "OIDC scopes must include 'openid'."
	}
	return ""
}

func auditOAuth(u *apiwrite.Unit, oauth *apiwrite.Record) error {
	changed := slices.DeleteFunc(slices.Clone(oauth.Changed), func(field string) bool { return field == "client_secret" || field == "updated_at" })
	return u.Audit("ui.oauth_setting.updated", apiwrite.M("team_id", nil, "resource", "oauth_setting", "oauth_setting_name", oauth.Text("provider"),
		"provider", oauth.Text("provider"), "enabled", oauth.Get("enabled"), "changed_fields", changed))
}

// storeOAuth is SaveOauthSetting::handle(). It saves a provider that cannot be on as off, and returns the reason.
func storeOAuth(u *apiwrite.Unit, oauth *apiwrite.Record, data *apiwrite.Map) (problem string, err error) {
	if err := fillOAuth(oauth, data); err != nil {
		return "", err
	}
	if apiwrite.Bool(oauth.Get("enabled")) {
		if problem = oauthProblem(oauth, data); problem != "" {
			if err := oauth.Set("enabled", false); err != nil {
				return "", err
			}
			return problem, u.Save(oauth)
		}
	}
	if err := u.Save(oauth); err != nil {
		return "", err
	}
	return "", auditOAuth(u, oauth)
}

func storeRegistrationPolicy(u *apiwrite.Unit, settings *models.InstanceSettings, value any) error {
	if err := models.Update(u.Ctx, settings, apiwrite.M(registrationPolicy, apiwrite.Bool(value))); err != nil {
		return err
	}
	return u.Audit("ui.instance.authentication.updated", apiwrite.M("team_id", nil, "resource", "instance", "changed_fields", []string{registrationPolicy}))
}

func SaveRegistrationPolicy(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	in := apiwrite.Input{Map: apiwrite.M(registrationPolicy, c.Form().Get(registrationPolicy))}
	if errs := in.Validate(nil, apiwrite.F(registrationPolicy, "boolean")); errs.Any() {
		return answerOAuth(c, "", "", firstMessages(errs), nil)
	}
	err := read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		return storeRegistrationPolicy(u, settings, in.Get(registrationPolicy))
	})
	if err != nil {
		return nil, err
	}
	return answerOAuth(c, "success", "Authentication settings updated successfully!", nil, nil)
}

func oauthSaved(c *webauth.Context, provider, problem string) (*webauth.Response, error) {
	if problem != "" {
		return answerOAuth(c, "error", problem, nil, provider)
	}
	return answerOAuth(c, "success", "OAuth settings for "+provider+" updated successfully!", nil, provider)
}

func ToggleOAuth(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	provider, problem := c.Params["provider"], ""
	err := c.Write(func(u *apiwrite.Unit) error {
		list, err := oauthProviders(u)
		if err != nil {
			return err
		}
		oauth := oauthProvider(list, provider)
		if oauth == nil {
			return &webauth.Abort{Status: http.StatusNotFound}
		}
		data, err := oauthInput(c, u, oauth)
		if err != nil {
			return err
		}
		in := apiwrite.Input{Map: apiwrite.M("oauth_settings_map", apiwrite.M(provider, data))}
		if errs := in.Validate(nil, oauthRules(c, provider)...); errs.Any() {
			problem = errs.Summary()
			return nil
		}
		enabled := apiwrite.Bool(oauth.Get("enabled"))
		data.Set("enabled", !enabled)
		if !enabled {
			check := u.New("oauth_setting")
			if err := check.Set("provider", provider); err != nil {
				return err
			}
			if err := fillOAuth(check, data); err != nil {
				return err
			}
			if problem = oauthProblem(check, data); problem != "" {
				return nil
			}
		}
		problem, err = storeOAuth(u, oauth, data)
		return err
	})
	if err != nil {
		return nil, err
	}
	return oauthSaved(c, provider, problem)
}

// SaveOAuth saves the provider of the page, or every provider and the registration policy.
func SaveOAuth(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	selected, _ := c.Form().Get("selectedProvider").(string)
	var (
		problem  string
		disabled []string
		invalid  *apiwrite.Errors
	)
	err := read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		targets, err := oauthProviders(u)
		if err != nil {
			return err
		}
		if one := oauthProvider(targets, selected); one != nil {
			targets = []*apiwrite.Record{one}
		} else {
			selected = ""
		}
		data, all, rules := []*apiwrite.Map{}, apiwrite.M(), []apiwrite.FieldRules{}
		for _, oauth := range targets {
			values, err := oauthInput(c, u, oauth)
			if err != nil {
				return err
			}
			data = append(data, values)
			all.Set(oauth.Text("provider"), values)
			rules = append(rules, oauthRules(c, oauth.Text("provider"))...)
		}
		in := apiwrite.Input{Map: apiwrite.M("oauth_settings_map", all)}
		if selected == "" {
			in.Set(registrationPolicy, c.Form().Get(registrationPolicy))
			rules = append(rules, apiwrite.F(registrationPolicy, "boolean"))
		}
		if invalid = in.Validate(nil, rules...); invalid.Any() {
			return nil
		}
		if selected != "" {
			problem, err = storeOAuth(u, targets[0], data[0])
			return err
		}
		for i, oauth := range targets {
			if err := fillOAuth(oauth, data[i]); err != nil {
				return err
			}
			if apiwrite.Bool(oauth.Get("enabled")) {
				reason := ""
				if !couldBeEnabled(oauth, data[i]) {
					reason = "OAuth settings are incomplete for '" + oauth.Text("provider") + "'. Required fields are missing. The provider has been disabled."
				} else if !hasOpenID(oauth) {
					reason = "OIDC scopes must include 'openid'. The provider has been disabled."
				}
				if reason != "" {
					disabled = append(disabled, phpvalue.EscapeHTML(reason))
					if err := oauth.Set("enabled", false); err != nil {
						return err
					}
				}
			}
			if err := u.Save(oauth); err != nil {
				return err
			}
			if err := auditOAuth(u, oauth); err != nil {
				return err
			}
		}
		return storeRegistrationPolicy(u, settings, in.Get(registrationPolicy))
	})
	if err != nil {
		return nil, err
	}
	if invalid.Any() {
		return answerOAuth(c, "", "", firstMessages(invalid), nil)
	}
	if selected != "" {
		return oauthSaved(c, selected, problem)
	}
	toasts := []inertia.Props{}
	if disabled != nil {
		toasts = append(toasts, webshell.HtmlToast("error", strings.Join(disabled, "<br/>")))
	}
	webshell.FlashToasts(c, append(toasts, webshell.HtmlToast("success", "Instance settings updated successfully!"))...)
	return answerOAuth(c, "", "", nil, "*")
}
