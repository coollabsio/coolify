package teams

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/notificationchannels"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/smtpservers"
)

const (
	flag   = "sometimes|boolean"
	short  = "sometimes|nullable|string|max:255"
	email  = "sometimes|nullable|email"
	level  = "sometimes|integer|between:1,5"
	noCtrl = `not_regex:/[\x00-\x1F\x7F]/`
)

var eventRules = strings.Fields(`deployment_success deployment_failure status_change restart_limit_reached
	backup_success backup_failure scheduled_task_success scheduled_task_failure
	docker_cleanup_success docker_cleanup_failure server_disk_usage server_reachable
	server_unreachable server_patch server_auto_update traefik_outdated image_vulnerabilities`)

// secret is a credential that goes into an HTTP header.
func secret(name string) apiwrite.FieldRules { return apiwrite.F(name, short, noCtrl) }

// channelRules is NotificationsController::channelConfig()['rules'].
func channelRules(c *apiwrite.Call, channel string) []apiwrite.FieldRules {
	f := apiwrite.F
	url := func() apiwrite.FieldRules {
		name := channel + "_url"
		if channel == "discord" || channel == "slack" {
			name = channel + "_webhook_url"
		}
		return f(name, "sometimes|nullable|string", c.SafeWebhookURL(outbound.Rule{}))
	}
	var before, after []apiwrite.FieldRules
	switch channel {
	case "email":
		before = append(smtpRules(c), f("use_instance_email_settings", flag))
	case "discord":
		before = []apiwrite.FieldRules{url()}
		after = []apiwrite.FieldRules{f("discord_ping_enabled", flag), f("discord_ping_text", "sometimes|nullable|string|max:500")}
	case "slack":
		before = []apiwrite.FieldRules{url()}
	case "telegram":
		before = []apiwrite.FieldRules{f("telegram_token", short), f("telegram_chat_id", short)}
		for _, event := range eventRules {
			after = append(after, f("telegram_notifications_"+event+"_thread_id", short))
		}
	case "pushover":
		before = []apiwrite.FieldRules{f("pushover_user_key", short), f("pushover_api_token", short)}
	case "ntfy":
		before = []apiwrite.FieldRules{
			url(),
			f("ntfy_topic", "sometimes|nullable|string|max:64", `regex:/\A[a-zA-Z0-9_-]+\z/`),
			f("ntfy_auth_method", "sometimes|string|in:none,token,basic"),
			secret("ntfy_token"), secret("ntfy_username"), secret("ntfy_password"),
			f("ntfy_priority_success_events", level), f("ntfy_priority_info_events", level),
			f("ntfy_priority_warning_events", level), f("ntfy_priority_error_events", level),
		}
	case "gotify":
		before = []apiwrite.FieldRules{url(), secret("gotify_token")}
	case "webhook":
		before = []apiwrite.FieldRules{url(), f("webhook_authorization_header", "sometimes|nullable|string|max:4096", `not_regex:/[\r\n]/`)}
	}
	rules := before
	if channel != "email" {
		rules = append([]apiwrite.FieldRules{f(channel+"_enabled", flag)}, before...)
	}
	for _, event := range eventRules {
		rules = append(rules, f(event+"_"+channel+"_notifications", flag))
		if channel == "email" && event == "deployment_failure" {
			rules = append(rules, f("deployment_commit_details_email_notifications", flag))
		}
	}
	return append(rules, after...)
}

func smtpRules(c *apiwrite.Call) []apiwrite.FieldRules {
	f := apiwrite.F
	return []apiwrite.FieldRules{
		f("smtp_enabled", flag), f("smtp_from_address", email), f("smtp_from_name", short),
		f("smtp_recipients", "sometimes|nullable|string|max:1000"),
		f("smtp_host", short, apiwrite.RuleFunc(c.SafeSMTPHost)),
		f("smtp_port", "sometimes|nullable|integer|min:1|max:65535"),
		f("smtp_encryption", "sometimes|nullable|string|in:starttls,tls,none"),
		f("smtp_username", short), f("smtp_password", short),
		f("smtp_timeout", "sometimes|nullable|integer|min:0"),
		f("smtp_ehlo_domain", short, apiwrite.RuleFunc(apiwrite.ValidHostname)),
		f("resend_enabled", flag), f("resend_api_key", short), f("resend_from_address", email), f("resend_from_name", short),
	}
}

// boundCredentials must not follow a changed server URL to a new destination.
var boundCredentials = map[string][]string{
	"ntfy_url":   {"ntfy_token", "ntfy_username", "ntfy_password"},
	"gotify_url": {"gotify_token"},
}

// validateChannel checks the settings after the change, with the saved values of omitted fields. A change of only the
// events is always possible, because PHP stored channels without these checks.
func validateChannel(channel string, settings *apiwrite.Record, fields []string) *apiwrite.Errors {
	errs := apiwrite.NewErrors()
	if channel == "email" {
		return validateEmail(settings, fields)
	}
	dirty := settings.Dirty()
	if !apiwrite.Bool(settings.Get(channel + "_enabled")) {
		return errs
	}
	turnedOn := slices.Contains(dirty, channel+"_enabled")
	for _, name := range fields {
		message := notificationchannels.Requirement(name)
		if message != "" && (turnedOn || slices.Contains(dirty, name)) && apiwrite.Blank(settings.Get(name)) {
			errs.Add(name, message)
		}
	}
	return errs
}

func validateEmail(settings *apiwrite.Record, fields []string) *apiwrite.Errors {
	errs := apiwrite.NewErrors()
	connection := func(name string) bool {
		return strings.HasPrefix(name, "smtp_") || strings.HasPrefix(name, "resend_") || name == "use_instance_email_settings"
	}
	if apiwrite.Bool(settings.Get("use_instance_email_settings")) || !slices.ContainsFunc(settings.Dirty(), connection) {
		return errs
	}
	form, columns := apiwrite.M(), map[string]string{}
	for _, name := range fields {
		if !connection(name) {
			continue
		}
		parts := strings.Split(name, "_")
		for i := range parts[1:] {
			parts[i+1] = phpvalue.UCFirst(parts[i+1])
		}
		property := strings.Join(parts, "")
		columns[property] = name
		form.Set(property, settings.Get(name))
	}
	add := func(invalid *apiwrite.Errors) {
		invalid.All(func(property, message string) { errs.Add(columns[property], message) })
	}
	if apiwrite.Bool(settings.Get("smtp_enabled")) {
		add(smtpservers.Invalid(form, apiwrite.F("smtpHost", "required|string")))
	}
	if apiwrite.Bool(settings.Get("resend_enabled")) {
		add(smtpservers.InvalidResend(form))
	}
	return errs
}

// UpdateChannel is NotificationsController::updateChannel().
func UpdateChannel(channel string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.JSONBody()
		if err != nil {
			return nil, err
		}
		rules := channelRules(c, channel)
		allowed := make([]string, len(rules))
		for i, rule := range rules {
			allowed[i] = rule.Name
		}
		if i := slices.Index(allowed, "ntfy_auth_method"); i >= 0 {
			// The audit event has the order of the model, where the credentials come first.
			allowed = slices.Insert(slices.Delete(allowed, i, i+1), i+3, "ntfy_auth_method")
		}
		if errs := in.Validate(nil, rules...).Extra(in, allowed...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		settings, err := channelSettings(c, channel+"_notification_settings")
		if err != nil {
			return nil, err
		}
		if err := c.AuthorizeAdmin(""); err != nil {
			return nil, err
		}
		if err := settings.Fill(in.Map); err != nil {
			return nil, err
		}
		for url, credentials := range boundCredentials {
			if !slices.Contains(settings.Dirty(), url) {
				continue
			}
			for _, field := range credentials {
				if in.Has(field) {
					continue
				}
				if err := settings.Set(field, nil); err != nil {
					return nil, err
				}
			}
		}
		if channel == "ntfy" {
			if err := notificationchannels.ClearUnusedNtfy(settings); err != nil {
				return nil, err
			}
		}
		if errs := validateChannel(channel, settings, allowed); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		if err := c.Save(settings); err != nil {
			return nil, err
		}
		changed := []string{}
		for _, field := range allowed {
			if in.Has(field) {
				changed = append(changed, field)
			}
		}
		if err := c.Audit("api.notifications."+channel+".updated", apiwrite.M("team_id", c.P.TeamID, "changed_fields", changed)); err != nil {
			return nil, err
		}
		body, err := channels[channel].read(c.Ctx, c.Tx, c.P.TeamID, c.P.Sensitive)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, body)
	}
}

// channelSettings is firstOrCreate(). PHP keeps the new row also when it then
// denies the change.
func channelSettings(c *apiwrite.Call, kind string) (*apiwrite.Record, error) {
	settings, err := c.Load(kind, "team_id=$1", c.P.TeamID)
	if err != nil || settings != nil {
		return settings, err
	}
	err = c.Savepoint(func() (err error) {
		settings, err = c.Create(kind, apiwrite.M("team_id", c.P.TeamID))
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		return c.Load(kind, "team_id=$1", c.P.TeamID)
	}
	if err != nil {
		return nil, err
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	return c.Load(kind, "team_id=$1", c.P.TeamID)
}
