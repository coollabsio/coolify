package notifications

import (
	"errors"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/smtpservers"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
)

const commitDetails = "deploymentCommitDetailsEmailNotifications"

// emailGroups are the event lists of the email page. Their names differ from the lists of the channels.
var emailGroups = []struct {
	id, label string
	events    []event
}{
	{"deployment-email-events", "Deployments", groups[0].events}, {"resource-email-events", "Resources", groups[1].events}, {"backup-email-events", "Backups", groups[2].events},
	{"scheduled-task-email-events", "Scheduled tasks", groups[3].events},
	{"server-email-events", "Server", append([]event{groups[4].events[0], groups[4].events[1], {"serverDiskUsage", "Server disk usage"}}, groups[4].events[3:]...)},
}

// emailTexts are the text fields of the form that have a column.
var emailTexts = []string{
	"smtpServerName", "smtpFromAddress", "smtpFromName", "smtpHost", "smtpPort", "smtpEncryption", "smtpUsername", "smtpPassword", "smtpTimeout", "smtpEhloDomain",
	"resendApiKey", "resendFromAddress", "resendFromName",
}

func emailForm(c *webauth.Context) *apiwrite.Map {
	in, form := c.Form(), apiwrite.M()
	for _, field := range append(append([]string{}, emailTexts...), "emailProvider", "testEmailAddress") {
		value := in.Get(field)
		switch value.(type) {
		case nil, []any, *apiwrite.Map:
		case string:
			value = emptyToNil(value)
		default:
			value = emptyToNil(apiwrite.String(value))
		}
		form.Set(field, value)
	}
	if form.Get("emailProvider") == nil {
		form.Set("emailProvider", "none")
	}
	for _, field := range append([]string{"useInstanceEmailSettings", commitDetails}, eventProperties("email")...) {
		form.Set(field, in.Boolean(field, false))
	}
	return form
}

func provider(settings *apiwrite.Record) string {
	if provider := notify.Provider(apiwrite.Bool(settings.Get("resend_enabled")), apiwrite.Bool(settings.Get("smtp_enabled"))); provider != "" {
		return provider
	}
	return "none"
}

func savedEmailForm(c *webauth.Context, settings *apiwrite.Record) *apiwrite.Map {
	form := apiwrite.M()
	for _, field := range emailTexts {
		value := settings.Get(column(field))
		switch {
		case (field == "smtpPassword" || field == "resendApiKey") && !c.Team.Admin():
			value = nil
		case (field == "smtpPort" || field == "smtpTimeout") && value != nil:
			value = apiwrite.String(value)
		}
		form.Set(field, value)
	}
	form.Set("emailProvider", provider(settings))
	form.Set("testEmailAddress", c.User.Email)
	for _, field := range append([]string{"useInstanceEmailSettings", commitDetails}, eventProperties("email")...) {
		form.Set(field, apiwrite.Bool(settings.Get(column(field))))
	}
	return form
}

// Email shows the email settings of the team.
func Email(c *webauth.Context) (*webauth.Response, error) { return showEmail(c, nil, false, false) }

// answerEmail renders the page for a form. The browser keeps the URL of the page.
func answerEmail(c *webauth.Context, form *apiwrite.Map, isNew, failed bool) (*webauth.Response, error) {
	c.RenderAs(c.Path("notifications.email"))
	return showEmail(c, form, isNew, failed)
}

// showEmail renders the page. The form is that of the request, or nil for the saved settings.
func showEmail(c *webauth.Context, form *apiwrite.Map, isNew, failed bool) (*webauth.Response, error) {
	var props inertia.Props
	err := read(c, "email", func(_ *apiwrite.Unit, settings *apiwrite.Record) error {
		if form == nil {
			form = savedEmailForm(c, settings)
		}
		lists := []any{}
		for _, group := range emailGroups {
			events := []any{}
			for _, event := range group.events {
				events = append(events, eventItem(event, "email", form.Get(eventProperty(event.key, "email"))))
			}
			lists = append(lists, inertia.P("id", group.id, "label", group.label, "events", events))
		}
		canTest := c.Team.Admin()
		disabled := "Only admins can send a test email."
		if canTest {
			disabled = "Save an email provider first."
		}
		url := func(action string) string { return c.Path("notifications.email." + action) }
		search, err := searchItems(c)
		if err != nil {
			return err
		}
		props = inertia.P(
			"title", "Notifications | Coolify", "form", form, "isNewSmtpServer", isNew, "failed", failed, "activeEmailProvider", provider(settings),
			"providerLabels", inertia.P("none", "None", "smtp", "SMTP", "resend", "Resend"), "isCloud", c.Cloud(), "canUpdate", c.Team.Admin(), "eventGroups", lists,
			"activeSmtpServerName", smtpservers.Name(settings), "smtpServerOptions", smtpservers.Options(settings), "smtpPresets", smtpservers.PresetProps(),
			"sendTest", inertia.P("enabled", canTest && (provider(settings) != "none" || apiwrite.Bool(settings.Get("use_instance_email_settings"))), "disabledTitle", disabled),
			"searchItems", search,
			"urls", inertia.P("save", url("save"), "instantSave", url("instant-save"), "commitDetails", url("commit-details"), "event", url("event"), "test", url("test"),
				"switchServer", url("smtp-server.switch"), "addServer", url("smtp-server.add"), "renameServer", url("smtp-server.rename"), "deleteServer", url("smtp-server.delete")),
		)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.Render("Notifications/Email", props)
}

func isNewServer(c *webauth.Context) bool { return c.Form().Boolean("isNewSmtpServer", false) }

// errKept shows the form again without a message.
var errKept = errors.New("nothing was saved")

// emailAction answers a form of the page. success is the text after fn: the page then shows the saved settings.
func emailAction(c *webauth.Context, form *apiwrite.Map, fn func(u *apiwrite.Unit, settings *apiwrite.Record) (success string, err error)) (*webauth.Response, error) {
	success := ""
	err := change(c, "email", func(u *apiwrite.Unit, settings *apiwrite.Record) (err error) {
		success, err = fn(u, settings)
		return err
	})
	if err == errKept {
		return answerEmail(c, form, isNewServer(c), false)
	}
	if err != nil {
		return emailFailed(c, form, err)
	}
	webform.Toast(c, "success", success)
	return answerEmail(c, nil, false, false)
}

func emailFailed(c *webauth.Context, form *apiwrite.Map, err error) (*webauth.Response, error) {
	text, ok := webform.Message(err)
	if !ok {
		return nil, err
	}
	webform.Toast(c, "error", text)
	return answerEmail(c, form, isNewServer(c), true)
}

const emailSaved = "Email notifications settings updated."

// smtpHostRule checks a new host. A saved host is checked again before each email, so an unchanged one does not block the save.
func smtpHostRule(c *webauth.Context, settings *apiwrite.Record, form *apiwrite.Map, rules string) apiwrite.FieldRules {
	if form.Get("smtpHost") == settings.Get("smtp_host") {
		return apiwrite.F("smtpHost", rules)
	}
	return apiwrite.F("smtpHost", rules, apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		return apiwrite.SafeSMTPHost(c, c.App.Write.HTTP, value, c.RouteURL("settings.advanced"), c.User.InstanceAdmin)
	}))
}

func comparable(value any) bool {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return false
	}
	return true
}

func SaveEmail(c *webauth.Context) (*webauth.Response, error) {
	form := emailForm(c)
	return emailAction(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) (string, error) {
		smtp, resend := settings.Get("smtp_enabled"), settings.Get("resend_enabled")
		if form.Get("useInstanceEmailSettings") == false {
			chosen := form.Get("emailProvider")
			smtp, resend = chosen == "smtp", chosen == "resend"
			var errs *apiwrite.Errors
			switch {
			case smtp == true && !comparable(form.Get("smtpHost")):
				return "", errors.New("the SMTP host is not a text")
			case smtp == true:
				errs = smtpservers.Invalid(form, smtpHostRule(c, settings, form, "required|string"))
			case resend == true:
				errs = smtpservers.InvalidResend(form)
			}
			if err := refused(errs); err != nil {
				if c.Form().Boolean("select", false) {
					return "", errKept
				}
				return "", err
			}
		}
		return emailSaved, storeEmail(c, u, settings, form, smtp, resend)
	})
}

// InstantSaveEmail turns both providers off and saves the form.
func InstantSaveEmail(c *webauth.Context) (*webauth.Response, error) {
	form := emailForm(c)
	return emailAction(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) (string, error) {
		return emailSaved, storeEmail(c, u, settings, form, false, false)
	})
}

// saveKept saves the form without a change of the provider.
func saveKept(c *webauth.Context, form *apiwrite.Map, undo func(saved bool), property string) (*webauth.Response, error) {
	return emailAction(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) (string, error) {
		saved := apiwrite.Bool(settings.Get(column(property)))
		err := storeEmail(c, u, settings, form, settings.Get("smtp_enabled"), settings.Get("resend_enabled"))
		if err != nil {
			undo(saved)
		}
		return emailSaved, err
	})
}

func SaveCommitDetails(c *webauth.Context) (*webauth.Response, error) {
	form := emailForm(c)
	return saveKept(c, form, func(saved bool) { form.Set(commitDetails, saved) }, commitDetails)
}

func ToggleEmailEvent(c *webauth.Context) (*webauth.Response, error) {
	property, err := toggledEvent(c, "email")
	if err != nil {
		return nil, err
	}
	form := emailForm(c)
	before := form.Get(property) == true
	form.Set(property, !before)
	return saveKept(c, form, func(bool) { form.Set(property, before) }, property)
}

// storeEmail validates every field and saves the settings.
func storeEmail(c *webauth.Context, u *apiwrite.Unit, settings *apiwrite.Record, form *apiwrite.Map, smtp, resend any) error {
	smtp, resend = apiwrite.Bool(smtp), apiwrite.Bool(resend)
	const text = "nullable|string"
	rules := []apiwrite.FieldRules{
		apiwrite.F("smtpFromAddress", "nullable|email"), apiwrite.F("smtpFromName", text), apiwrite.F("smtpHost", text), apiwrite.F("smtpPort", "nullable|numeric|min:1|max:65535"),
		apiwrite.F("smtpEncryption", "nullable|string|in:starttls,tls,none"), apiwrite.F("smtpUsername", text), apiwrite.F("smtpPassword", text), apiwrite.F("smtpTimeout", "nullable|numeric"),
		apiwrite.F("smtpEhloDomain", text), apiwrite.F("resendApiKey", text), apiwrite.F("resendFromAddress", "nullable|email"), apiwrite.F("resendFromName", text),
		apiwrite.F("emailProvider", "required|in:none,smtp,resend"), apiwrite.F("testEmailAddress", "nullable|email"),
	}
	in := apiwrite.Input{Map: form}
	for _, errs := range []func() *apiwrite.Errors{
		func() *apiwrite.Errors { return in.Validate(nil, rules...) },
		func() *apiwrite.Errors {
			return in.Validate(nil, apiwrite.F("smtpEhloDomain", text, apiwrite.RuleFunc(apiwrite.ValidHostname)))
		},
		func() *apiwrite.Errors { return in.Validate(nil, smtpHostRule(c, settings, form, text)) },
	} {
		if err := refused(errs()); err != nil {
			return err
		}
	}
	if err := settings.Set("smtp_enabled", smtp); err != nil {
		return err
	}
	if isNewServer(c) {
		if err := smtpservers.KeepActive(settings); err != nil {
			return err
		}
	}
	if err := settings.Set("resend_enabled", resend); err != nil {
		return err
	}
	for _, field := range append(append(append([]string{}, emailTexts...), "useInstanceEmailSettings", commitDetails), eventProperties("email")...) {
		if err := settings.Set(column(field), form.Get(field)); err != nil {
			return err
		}
	}
	return saveEmailSettings(c, u, settings)
}

func saveEmailSettings(c *webauth.Context, u *apiwrite.Unit, settings *apiwrite.Record) error {
	return save(c, u, settings, "email", "smtp_password", "resend_api_key")
}

// SendTestEmail sends a test email with the saved settings, at most once in 10 seconds for the team.
func SendTestEmail(c *webauth.Context) (*webauth.Response, error) {
	form := emailForm(c)
	if err := change(c, "email", func(*apiwrite.Unit, *apiwrite.Record) error { return nil }); err != nil {
		return nil, err
	}
	err := refused(apiwrite.Input{Map: form}.Validate(apiwrite.Messages{
		"testEmailAddress.required": "Test email address is required.", "testEmailAddress.email": "Please enter a valid email address.",
	}, apiwrite.F("testEmailAddress", "required|email")))
	if err == nil {
		var allowed bool
		allowed, err = c.Attempt("test-email:"+strconv.FormatInt(c.Team.ID, 10), 0, 10, func() error {
			if err := notify.TeamTestEmail(c, webshell.Jobs(c), c.Team.ID, apiwrite.String(form.Get("testEmailAddress"))); err != nil {
				return webform.Refusal(err.Error())
			}
			return nil
		})
		if err == nil && !allowed {
			err = webform.Refusal("Too many messages sent!")
		}
	}
	if err != nil {
		return emailFailed(c, form, err)
	}
	webform.Toast(c, "success", "Test Email sent.")
	return answerEmail(c, form, isNewServer(c), false)
}

func SwitchSMTPServer(c *webauth.Context) (*webauth.Response, error) {
	id, isText := c.Form().Get("id").(string)
	return emailAction(c, emailForm(c), func(u *apiwrite.Unit, settings *apiwrite.Record) (string, error) {
		if !isText || id == "active" {
			return "", errKept
		}
		found, err := smtpservers.Switch(settings, id)
		if err != nil {
			return "", err
		}
		if !found {
			return "", webform.Refusal("This SMTP server does not exist anymore. Reload the page.")
		}
		return "Switched to SMTP server " + smtpservers.Name(settings) + ".", saveEmailSettings(c, u, settings)
	})
}

// AddSMTPServer fills the form with the template of a new server. The next save adds it.
func AddSMTPServer(c *webauth.Context) (*webauth.Response, error) {
	form := emailForm(c)
	if err := change(c, "email", func(*apiwrite.Unit, *apiwrite.Record) error { return nil }); err != nil {
		return nil, err
	}
	name, template := c.Form().Get("name"), c.Form().Get("template")
	if err := refused(smtpservers.InvalidNew(name, template)); err != nil {
		return emailFailed(c, form, err)
	}
	form.Set("smtpServerName", name)
	for _, field := range []string{"smtpHost", "smtpPort", "smtpUsername", "smtpPassword", "smtpTimeout", "smtpEhloDomain"} {
		form.Set(field, nil)
	}
	form.Set("smtpEncryption", "starttls")
	for _, preset := range smtpservers.Presets {
		if template == preset.Key {
			form.Set("smtpHost", preset.Host)
			form.Set("smtpPort", strconv.Itoa(preset.Port))
			form.Set("smtpEncryption", preset.Encryption)
			form.Set("smtpUsername", preset.Username)
		}
	}
	return answerEmail(c, form, true, false)
}

func RenameSMTPServer(c *webauth.Context) (*webauth.Response, error) {
	form, name := emailForm(c), c.Form().Get("name")
	err := change(c, "email", func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := refused(smtpservers.InvalidName(name)); err != nil {
			return err
		}
		if err := settings.Set("smtp_server_name", name); err != nil {
			return err
		}
		return saveEmailSettings(c, u, settings)
	})
	if err != nil {
		return emailFailed(c, form, err)
	}
	form.Set("smtpServerName", name)
	webform.Toast(c, "success", "SMTP server renamed.")
	return answerEmail(c, form, false, false)
}

func DeleteSMTPServer(c *webauth.Context) (*webauth.Response, error) {
	return emailAction(c, emailForm(c), func(u *apiwrite.Unit, settings *apiwrite.Record) (string, error) {
		name := smtpservers.Name(settings)
		deleted, err := smtpservers.DeleteActive(settings)
		if err != nil {
			return "", err
		}
		if !deleted {
			return "", webform.Refusal("This is the only SMTP server. To stop using SMTP, select another provider.")
		}
		return "SMTP server " + name + " deleted. Now using " + smtpservers.Name(settings) + ".", saveEmailSettings(c, u, settings)
	})
}
