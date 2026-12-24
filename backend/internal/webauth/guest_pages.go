package webauth

import (
	"strconv"
	"strings"

	"app/internal/inertia"
	"app/internal/phpserialize"
)

func (a *App) registerGuestPages() {
	a.Handle("login", (*Context).loginPage)
	a.Handle("register", (*Context).registerPage)
	a.Handle("password.request", (*Context).forgotPage)
	a.Handle("password.reset", (*Context).resetPage)
	a.Handle("password.confirm", (*Context).confirmPage)
	a.Handle("two-factor.login", (*Context).challengePage)
	a.Handle("verify.email", (*Context).verifyPage)
}

// flashed is a text of the session for a prop, or null.
func (c *Context) flashed(key string) any {
	if text, ok := c.Session.Get(key).Str(); ok {
		return text
	}
	return nil
}

// authPage is FortifyServiceProvider::authView().
func (c *Context) authPage(component string, props inertia.Props) (*Response, error) {
	messages := []string{}
	for _, e := range c.Session.Messages("") {
		messages = append(messages, e.Message)
	}
	return c.Render(component, append(inertia.P("title", "Coolify", "status", c.flashed("status"), "errorMessages", messages), props...))
}

// firstErrors has the first message of each named field. PHP sends an empty list, not an object, without a message.
func (c *Context) firstErrors(fields ...string) any {
	out := inertia.Props{}
	messages := c.Session.Messages("")
	for _, field := range fields {
		for _, e := range messages {
			if e.Field == field {
				out = append(out, inertia.Prop{Name: field, Value: e.Message})
				break
			}
		}
	}
	if len(out) == 0 {
		return []string{}
	}
	return out
}

func (c *Context) passkeyRoutes(action string) inertia.Props {
	return inertia.P("options", c.RouteURL("passkey."+action+"-options"), "submit", c.RouteURL("passkey."+action))
}

type loginProvider struct {
	name, label                  string
	client, secret, tenant, base bool
	registers, usable            bool
}

func (c *Context) loginProviders() ([]loginProvider, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT provider,COALESCE(custom_label,''),COALESCE(btrim(client_id),'')<>'',COALESCE(client_secret,'')<>'',COALESCE(btrim(tenant),'')<>'',
 COALESCE(btrim(base_url),'')<>'',COALESCE(allow_registration,false) FROM oauth_settings WHERE enabled ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []loginProvider
	for rows.Next() {
		var p loginProvider
		if err := rows.Scan(&p.name, &p.label, &p.client, &p.secret, &p.tenant, &p.base, &p.registers); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.label) == "" {
			p.label = providerLabel(p.name)
		}
		p.usable = p.client && p.secret
		switch p.name {
		case "azure":
			p.usable = p.usable && p.tenant
		case "authentik", "clerk", "oidc":
			p.usable = p.usable && p.base
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func providerLabel(provider string) string {
	if label := Setting("OIDC_LOGIN_LABEL", ""); provider == "oidc" && strings.TrimSpace(label) != "" {
		return label
	}
	name, found := map[string]string{"authentik": "Authentik", "azure": "Microsoft", "bitbucket": "Bitbucket", "clerk": "Clerk", "discord": "Discord", "github": "GitHub",
		"gitlab": "Gitlab", "google": "Google", "oidc": "SSO", "infomaniak": "Infomaniak", "zitadel": "Zitadel"}[provider]
	if !found {
		return "auth.login." + provider
	}
	return "Login with " + name
}

func (c *Context) hasUsers() (found bool, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&found)
	return found, err
}

func (c *Context) loginPage() (*Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	users, err := c.hasUsers()
	if err != nil {
		return nil, err
	}
	if !users && settings.PasswordRegistration {
		return c.Redirect(c.Path("register")), nil
	}
	providers, err := c.loginProviders()
	if err != nil {
		return nil, err
	}
	party, err := c.relyingParty()
	if err != nil {
		return nil, err
	}
	registers, buttons := false, []inertia.Props{}
	for _, p := range providers {
		registers = registers || p.usable && (settings.Registration || p.registers)
		var icon any
		if p.name != "oidc" {
			icon = c.URL("svgs/" + p.name + ".svg")
		}
		buttons = append(buttons, inertia.P("redirectUrl", "/auth/"+p.name+"/redirect", "iconUrl", icon, "label", p.label))
	}
	var defaults any
	if c.App.Env == "local" {
		defaults = inertia.P("email", "test@example.com", "password", "password")
	}
	return c.authPage("Auth/Login", inertia.P(
		"isRegistrationEnabled", settings.PasswordRegistration,
		"canRegisterWithOauth", registers,
		"oauthProviders", buttons,
		"passkeysAvailable", party != nil,
		"passkeyRoutes", c.passkeyRoutes("login"),
		"transactionalEmails", settings.Mail,
		"defaults", defaults,
		"error", c.flashed("error"),
		"labels", inertia.P("email", "Email", "password", "Password", "forgotPassword", "Forgot password?",
			"forgotPasswordDisabled", "Password reset is unavailable because transactional email (SMTP or Resend) is not configured on this instance.",
			"login", "Login", "registerNow", "Register", "registerWithOauth", "Only OAuth registration is enabled.",
			"registrationDisabled", "Registration is disabled. Please contact the administrator."),
	))
}

// setupWindow is App\Support\RootSetupWindow.
type setupWindow struct{ predefined, pending, open bool }

const setupWindowKey = "root-setup-window-closes-at"

func (c *Context) setupWindow() (setupWindow, error) {
	given := func(name string) bool {
		value := Setting(name, "")
		return value != "" && value != "0" && !strings.EqualFold(value, "false")
	}
	if given("ROOT_USER_EMAIL") && given("ROOT_USER_PASSWORD") {
		return setupWindow{predefined: true}, nil
	}
	stored, err := c.App.Cached(c, setupWindowKey)
	if err != nil {
		return setupWindow{}, err
	}
	closes, err := strconv.ParseInt(stored, 10, 64)
	return setupWindow{pending: stored == "", open: err == nil && c.App.Now().Unix() < closes}, nil
}

// old is the value of a field in the last refused form.
func (c *Context) old(field string) any {
	if value := c.Session.Get("_old_input." + field); value.Kind() != phpserialize.Null {
		return value
	}
	return ""
}

func (c *Context) registerPage() (*Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	if !settings.PasswordRegistration {
		return c.Redirect(c.Path("login")), nil
	}
	users, err := c.hasUsers()
	if err != nil {
		return nil, err
	}
	window := setupWindow{open: true}
	if !users {
		if window, err = c.setupWindow(); err != nil {
			return nil, err
		}
	}
	name, email := c.old("name"), c.old("email")
	if c.App.Env == "local" {
		if name == "" {
			name = "test3 normal user"
		}
		if email == "" {
			email = "test3@example.com"
		}
	}
	return c.authPage("Auth/Register", inertia.P(
		"isFirstUser", !users,
		"isRootUserPredefined", window.predefined,
		"isRootSetupWindowPending", window.pending,
		"isRootSetupWindowClosed", !window.open,
		"rootSetupMinutes", 10,
		"old", inertia.P("name", name, "email", email),
		"loginUrl", c.RouteURL("login"),
		"fieldErrors", c.firstErrors("name", "email", "password", "password_confirmation"),
		"labels", inertia.P("name", "Name", "email", "Email", "password", "Password", "passwordAgain", "Password again", "alreadyRegistered", "Already registered?"),
	))
}

func (c *Context) forgotPage() (*Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	return c.authPage("Auth/ForgotPassword", inertia.P("transactionalEmails", settings.Mail, "docsUrl", "https://coolify.io/docs",
		"labels", inertia.P("email", "Email", "sendEmail", "Send password reset email")))
}

func (c *Context) resetPage() (*Response, error) {
	return c.authPage("Auth/ResetPassword", inertia.P("token", c.Params["token"], "email", c.Input.String("email"),
		"fieldErrors", c.firstErrors("password", "password_confirmation"),
		"labels", inertia.P("password", "Password", "passwordAgain", "Password again", "resetPassword", "Reset password")))
}

func (c *Context) confirmPage() (*Response, error) {
	party, err := c.relyingParty()
	if err != nil {
		return nil, err
	}
	usable := false
	if party != nil {
		if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM passkeys WHERE user_id=$1)`, c.User.ID).Scan(&usable); err != nil {
			return nil, err
		}
	}
	return c.authPage("Auth/ConfirmPassword", inertia.P("canConfirmWithPasskey", usable, "passkeyRoutes", c.passkeyRoutes("confirm"),
		"labels", inertia.P("password", "Password", "confirmPassword", "Confirm password")))
}

// challengePage sends a browser without a pending challenge back to the login.
func (c *Context) challengePage() (*Response, error) {
	user, err := c.challenged()
	if err != nil {
		return nil, err
	}
	if user == nil {
		return c.Redirect(c.Path("login")), nil
	}
	return c.authPage("Auth/TwoFactorChallenge", inertia.P("labels", inertia.P("recoveryCode", "Recovery code")))
}

func (c *Context) verifyPage() (*Response, error) {
	return c.Render("Auth/VerifyEmail", inertia.P("title", "Coolify"))
}
