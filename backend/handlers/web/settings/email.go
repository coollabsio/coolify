package settings

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/smtpservers"
	"app/internal/webauth"
	"app/internal/webform"
)

// emailColumns are the text fields of the form with their columns.
var emailColumns = [][2]string{
	{"smtpServerName", "smtp_server_name"}, {"smtpFromAddress", "smtp_from_address"}, {"smtpFromName", "smtp_from_name"}, {"smtpHost", "smtp_host"},
	{"smtpPort", "smtp_port"}, {"smtpEncryption", "smtp_encryption"}, {"smtpUsername", "smtp_username"}, {"smtpTimeout", "smtp_timeout"},
	{"smtpEhloDomain", "smtp_ehlo_domain"}, {"notificationFromAddress", "notification_from_address"}, {"notificationFromName", "notification_from_name"},
	{"resendFromAddress", "resend_from_address"}, {"resendFromName", "resend_from_name"},
}

func provider(settings *apiwrite.Record) string {
	if provider := notify.Provider(apiwrite.Bool(settings.Get("resend_enabled")), apiwrite.Bool(settings.Get("smtp_enabled"))); provider != "" {
		return provider
	}
	return "none"
}

// Email shows the email settings.
func Email(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	return showEmail(c, false)
}

// showEmail renders the page. After a failed action the form keeps the values of the user.
func showEmail(c *webauth.Context, failed bool) (*webauth.Response, error) {
	var props inertia.Props
	err := change(c, func(_ *apiwrite.Unit, settings *apiwrite.Record) error {
		active := provider(settings)
		form := inertia.P("emailProvider", active)
		for _, field := range emailColumns {
			value := settings.Get(field[1])
			if (field[1] == "smtp_port" || field[1] == "smtp_timeout") && value != nil {
				value = apiwrite.String(value)
			}
			form = form.With(field[0], value)
		}
		disabled := "Only admins can send a test email."
		if active == "none" {
			disabled = "Save an email provider first."
		}
		props = inertia.P(
			"title", "Transactional Email | Coolify", "form", form,
			"savedSecrets", inertia.P("smtpPassword", !webform.Blank(settings.Get("smtp_password")), "resendApiKey", !webform.Blank(settings.Get("resend_api_key"))),
			"activeEmailProvider", active, "providerLabels", inertia.P("none", "None", "smtp", "SMTP", "resend", "Resend"),
			"activeSmtpServerName", smtpservers.Name(settings), "smtpServerOptions", smtpservers.Options(settings), "smtpPresets", smtpservers.PresetProps(),
			"sendTest", inertia.P("enabled", active != "none", "disabledTitle", disabled, "recipient", c.User.Email),
			"urls", inertia.P("save", c.Path("settings.email.save"), "test", c.Path("settings.email.test"), "switchServer", c.Path("settings.email.smtp-server.switch"),
				"addServer", c.Path("settings.email.smtp-server.add"), "renameServer", c.Path("settings.email.smtp-server.rename"),
				"deleteServer", c.Path("settings.email.smtp-server.delete")),
			"failed", failed,
		)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.Render("Settings/Email", props)
}

// EmailAction answers a form of the page. fn returns the message of the success toast, or none.
func EmailAction(fn func(c *webauth.Context) (string, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		if !c.User.InstanceAdmin() {
			return nil, &webauth.Abort{Status: http.StatusForbidden}
		}
		c.RenderAs(c.Path("settings.email"))
		message, err := fn(c)
		if err == errNothing {
			return showEmail(c, true)
		}
		if err != nil {
			return emailFailed(c, err)
		}
		if err := answer(c, nil, message); err != nil {
			return nil, err
		}
		return showEmail(c, false)
	}
}

func emailFailed(c *webauth.Context, err error) (*webauth.Response, error) {
	if err := answer(c, err, ""); err != nil {
		return nil, err
	}
	return showEmail(c, true)
}

// storeEmail is SaveInstanceEmailSettings::handle().
func storeEmail(u *apiwrite.Unit, settings *apiwrite.Record) error {
	return save(u, settings, "ui.settings.email.updated", "email")
}

// emailInput reads the form. A secret that the form did not send keeps its saved value. A new SMTP server starts without a password.
func emailInput(c *webauth.Context, settings *apiwrite.Record) apiwrite.Input {
	in, data := c.Form(), apiwrite.M()
	for _, field := range emailColumns {
		value := in.Get(field[0])
		switch value.(type) {
		case nil, []any, *apiwrite.Map:
		case string:
			value = emptyToNil(value)
		default:
			value = apiwrite.String(value)
		}
		data.Set(field[0], value)
	}
	for _, field := range [][2]string{{"smtpPassword", "smtp_password"}, {"resendApiKey", "resend_api_key"}} {
		switch {
		case in.Has(field[0]):
			data.Set(field[0], emptyToNil(in.Get(field[0])))
		case field[0] == "smtpPassword" && in.Boolean("isNewSmtpServer", false):
			data.Set(field[0], nil)
		default:
			data.Set(field[0], settings.Get(field[1]))
		}
	}
	provider, _ := in.Get("emailProvider").(string)
	if !slices.Contains([]string{"smtp", "resend"}, provider) {
		provider = "none"
	}
	data.Set("emailProvider", provider)
	data.Set("smtpEnabled", provider == "smtp")
	data.Set("resendEnabled", provider == "resend")
	return apiwrite.Input{Map: data}
}

func emptyToNil(value any) any {
	if value == "" {
		return nil
	}
	return value
}

const emailText = "nullable|string"

func refused(errs *apiwrite.Errors) error {
	if errs != nil && errs.Any() {
		return webform.Refusal(errs.Summary())
	}
	return nil
}

// SaveEmail saves the form of the email settings.
func SaveEmail(c *webauth.Context) (string, error) {
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		data := emailInput(c, settings)
		var errs *apiwrite.Errors
		switch data.Get("emailProvider") {
		case "smtp":
			if !scalar(data.Get("smtpHost")) {
				return errors.New("the SMTP host is not a text")
			}
			errs = smtpservers.Invalid(data.Map, apiwrite.F("smtpHost", "required|string"))
		case "resend":
			errs = smtpservers.InvalidResend(data.Map)
		}
		if err := refused(errs); err != nil {
			// Selecting a provider with an empty required field saves nothing and shows no error.
			if c.Form().Boolean("select", false) {
				return errNothing
			}
			return err
		}
		if err := refused(data.Validate(nil,
			apiwrite.F("smtpEnabled", "boolean"), apiwrite.F("smtpFromAddress", "nullable|email"), apiwrite.F("smtpFromName", emailText),
			apiwrite.F("notificationFromAddress", "nullable|email"), apiwrite.F("notificationFromName", "nullable|string|max:255"), apiwrite.F("smtpHost", emailText),
			apiwrite.F("smtpPort", "nullable|numeric|min:1|max:65535"), apiwrite.F("smtpEncryption", "nullable|string|in:starttls,tls,none"),
			apiwrite.F("smtpUsername", emailText), apiwrite.F("smtpPassword", emailText), apiwrite.F("smtpTimeout", "nullable|numeric"),
			apiwrite.F("smtpEhloDomain", emailText, apiwrite.RuleFunc(apiwrite.ValidHostname)), apiwrite.F("resendEnabled", "boolean"),
			apiwrite.F("resendApiKey", emailText), apiwrite.F("resendFromAddress", "nullable|email"), apiwrite.F("resendFromName", emailText),
			apiwrite.F("emailProvider", "required|in:none,smtp,resend"),
		)); err != nil {
			return err
		}
		if err := settings.Set("smtp_enabled", data.Get("smtpEnabled")); err != nil {
			return err
		}
		if c.Form().Boolean("isNewSmtpServer", false) {
			if err := smtpservers.KeepActive(settings); err != nil {
				return err
			}
		}
		for _, field := range [][2]string{
			{"smtpServerName", "smtp_server_name"}, {"smtpFromAddress", "smtp_from_address"}, {"smtpFromName", "smtp_from_name"}, {"smtpHost", "smtp_host"},
			{"smtpPort", "smtp_port"}, {"smtpEncryption", "smtp_encryption"}, {"smtpUsername", "smtp_username"}, {"smtpPassword", "smtp_password"},
			{"smtpTimeout", "smtp_timeout"}, {"smtpEhloDomain", "smtp_ehlo_domain"}, {"notificationFromAddress", "notification_from_address"},
			{"notificationFromName", "notification_from_name"}, {"resendEnabled", "resend_enabled"}, {"resendApiKey", "resend_api_key"},
			{"resendFromAddress", "resend_from_address"}, {"resendFromName", "resend_from_name"},
		} {
			if err := settings.Set(field[1], data.Get(field[0])); err != nil {
				return err
			}
		}
		return storeEmail(u, settings)
	})
	return "Transactional email settings updated.", err
}

func scalar(value any) bool {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return false
	}
	return true
}

// SendTestEmail saves the sender on the page and sends an email with it, at most once in 10 seconds for the team.
func SendTestEmail(c *webauth.Context) (string, error) {
	asNotification, to := c.Form().Boolean("testUsesNotificationSender", false), ""
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		data := emailInput(c, settings)
		to, _ = c.Form().Get("testEmailAddress").(string)
		data.Set("testEmailAddress", emptyToNil(to))
		sender := "nullable|email"
		if asNotification {
			sender = "required|email"
		}
		if err := refused(data.Validate(apiwrite.Messages{
			"notificationFromAddress.required": "Notification from address is required to test the notification sender.",
			"testEmailAddress.required":        "Test email address is required.", "testEmailAddress.email": "Please enter a valid email address.",
		}, apiwrite.F("testEmailAddress", "required|email"), apiwrite.F("notificationFromAddress", sender), apiwrite.F("notificationFromName", "nullable|string|max:255"))); err != nil {
			return err
		}
		columns := [][2]string{{"resendFromAddress", "resend_from_address"}, {"resendFromName", "resend_from_name"}}
		errs := (*apiwrite.Errors)(nil)
		if apiwrite.Bool(settings.Get("resend_enabled")) {
			data.Set("resendEnabled", true)
			errs = smtpservers.InvalidResend(data.Map)
		} else {
			columns = [][2]string{{"smtpFromAddress", "smtp_from_address"}, {"smtpFromName", "smtp_from_name"}}
			errs = smtpservers.Invalid(data.Map, apiwrite.F("smtpHost", "required|string"))
		}
		if err := refused(errs); err != nil {
			return err
		}
		for _, field := range append(columns, [][2]string{{"notificationFromAddress", "notification_from_address"}, {"notificationFromName", "notification_from_name"}}...) {
			if err := settings.Set(field[1], data.Get(field[0])); err != nil {
				return err
			}
		}
		return storeEmail(u, settings)
	})
	if err != nil {
		return "", err
	}
	allowed, err := c.Attempt("test-email:"+strconv.FormatInt(c.Team.ID, 10), 0, 10, func() error {
		if err := notify.InstanceTestEmail(c, deps(c), c.Team.ID, to, asNotification); err != nil {
			return webform.Refusal(err.Error())
		}
		return nil
	})
	if err == nil && !allowed {
		err = webform.Refusal("Too many messages sent!")
	}
	return "Test Email sent.", err
}

// SwitchSMTPServer uses another saved SMTP server.
func SwitchSMTPServer(c *webauth.Context) (message string, err error) {
	id, isText := c.Form().Get("id").(string)
	if !isText || id == "active" {
		return "", errNothing
	}
	err = change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		found, err := smtpservers.Switch(settings, id)
		if err != nil {
			return err
		}
		if !found {
			return webform.Refusal("This SMTP server does not exist anymore. Reload the page.")
		}
		message = "Switched to SMTP server " + smtpservers.Name(settings) + "."
		return storeEmail(u, settings)
	})
	return message, err
}

// AddSMTPServer checks the name and the template of a new server. The next save adds it.
func AddSMTPServer(c *webauth.Context) (string, error) {
	return "", refused(smtpservers.InvalidNew(c.Form().Get("name"), c.Form().Get("template")))
}

// RenameSMTPServer renames the active SMTP server.
func RenameSMTPServer(c *webauth.Context) (string, error) {
	name := c.Form().Get("name")
	if err := refused(smtpservers.InvalidName(name)); err != nil {
		return "", err
	}
	return "SMTP server renamed.", change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := settings.Set("smtp_server_name", name); err != nil {
			return err
		}
		return storeEmail(u, settings)
	})
}

// DeleteSMTPServer deletes the active SMTP server.
func DeleteSMTPServer(c *webauth.Context) (message string, err error) {
	err = change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		name := smtpservers.Name(settings)
		deleted, err := smtpservers.DeleteActive(settings)
		if err != nil {
			return err
		}
		if !deleted {
			return webform.Refusal("This is the only SMTP server. To stop using SMTP, select another provider.")
		}
		message = "SMTP server " + name + " deleted. Now using " + smtpservers.Name(settings) + "."
		return storeEmail(u, settings)
	})
	return message, err
}
