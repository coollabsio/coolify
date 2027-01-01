// Package smtpservers ports App\Traits\HasSmtpServers: named SMTP servers of the email settings of the instance and of a team.
//
// The smtp_* columns always hold the server in use. smtp_servers holds the other servers. The functions change the record
// but do not save it.
package smtpservers

import (
	"cmp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/phpvalue"
)

const defaultName = "Default"

// columns belong to one server, with its sender, because each server usually sends from its own verified domain.
var columns = []string{
	"smtp_from_address", "smtp_from_name", "smtp_host", "smtp_port", "smtp_encryption", "smtp_username", "smtp_password", "smtp_timeout", "smtp_ehlo_domain",
}

// Preset has the connection fields of a common email provider.
type Preset struct {
	Key, Label, Host string
	Port             int
	Encryption       string
	Username         any
}

// Presets is SmtpPresets::PRESETS.
var Presets = []Preset{
	{"postshiba", "PostShiba", "smtp.postshiba.com", 587, "starttls", nil},
	{"amazon-ses", "Amazon SES (us-east-1)", "email-smtp.us-east-1.amazonaws.com", 587, "starttls", nil},
	{"brevo", "Brevo", "smtp-relay.brevo.com", 587, "starttls", nil},
	{"gmail", "Gmail", "smtp.gmail.com", 587, "starttls", nil},
	{"mailgun", "Mailgun", "smtp.mailgun.org", 587, "starttls", nil},
	{"mailjet", "Mailjet", "in-v3.mailjet.com", 587, "starttls", nil},
	{"microsoft-365", "Microsoft 365", "smtp.office365.com", 587, "starttls", nil},
	{"postmark", "Postmark", "smtp.postmarkapp.com", 587, "starttls", nil},
	{"proton-mail", "Proton Mail", "smtp.protonmail.ch", 587, "starttls", nil},
	{"resend", "Resend", "smtp.resend.com", 465, "tls", "resend"},
	{"sendgrid", "SendGrid", "smtp.sendgrid.net", 587, "starttls", "apikey"},
	{"zoho", "Zoho Mail", "smtp.zoho.com", 465, "tls", nil},
}

// PresetProps are the presets for the pages.
func PresetProps() []any {
	out := []any{}
	for _, p := range Presets {
		out = append(out, inertia.P("value", p.Key, "label", p.Label, "host", p.Host, "port", apiwrite.String(p.Port), "encryption", p.Encryption, "username", p.Username))
	}
	return out
}

// requiresLogin tells whether the host belongs to a provider of the presets. All of them need a username and a password.
func requiresLogin(host string) bool {
	host = phpvalue.ASCIILower(phpvalue.StrTrim(host))
	return slices.ContainsFunc(Presets, func(p Preset) bool { return p.Host == host })
}

// loginRule is Rule::requiredIf(SmtpPresets::requiresLogin($host)).
func loginRule(host string) string {
	if requiresLogin(host) {
		return "required"
	}
	return "nullable"
}

// Provider is the active email provider: "smtp", "resend" or "none".
func Provider(settings *apiwrite.Record) string {
	return cmp.Or(notify.Provider(apiwrite.Bool(settings.Get("resend_enabled")), apiwrite.Bool(settings.Get("smtp_enabled"))), "none")
}

// Name is smtpServerName().
func Name(settings *apiwrite.Record) string {
	if name := settings.Get("smtp_server_name"); !apiwrite.Blank(name) {
		return apiwrite.String(name)
	}
	return defaultName
}

func saved(settings *apiwrite.Record) []*apiwrite.Map {
	list, _ := settings.Get("smtp_servers").([]any)
	out := []*apiwrite.Map{}
	for _, item := range list {
		if server, ok := item.(*apiwrite.Map); ok {
			out = append(out, server)
		}
	}
	return out
}

func keep(settings *apiwrite.Record, servers []*apiwrite.Map) error {
	list := []any{}
	for _, server := range servers {
		list = append(list, server)
	}
	return settings.Set("smtp_servers", list)
}

// Options are the servers of the listbox: the server in use first.
func Options(settings *apiwrite.Record) []any {
	out := []any{inertia.P("value", "active", "label", Name(settings))}
	for _, server := range saved(settings) {
		out = append(out, inertia.P("value", apiwrite.String(server.Get("id")), "label", apiwrite.String(server.Get("name"))))
	}
	return out
}

// KeepActive puts the server in use in the saved list, so that new values can replace it. A server without a host is not kept.
func KeepActive(settings *apiwrite.Record) error {
	if apiwrite.Blank(settings.Get("smtp_host")) {
		return nil
	}
	server := apiwrite.M("id", phpvalue.UUID(), "name", Name(settings))
	for _, column := range columns {
		server.Set(column, settings.Get(column))
	}
	return keep(settings, append(saved(settings), server))
}

// Switch uses the saved server with the ID and keeps the server in use. It returns false for an unknown ID.
func Switch(settings *apiwrite.Record, id string) (bool, error) {
	servers := saved(settings)
	target := slices.IndexFunc(servers, func(server *apiwrite.Map) bool { return server.Get("id") == any(id) })
	if target < 0 {
		return false, nil
	}
	server := servers[target]
	if err := keep(settings, slices.Delete(servers, target, target+1)); err != nil {
		return false, err
	}
	if err := KeepActive(settings); err != nil {
		return false, err
	}
	return true, use(settings, server)
}

// DeleteActive deletes the server in use and uses the first saved server. It returns false when there is no other server.
func DeleteActive(settings *apiwrite.Record) (bool, error) {
	servers := saved(settings)
	if len(servers) == 0 {
		return false, nil
	}
	if err := keep(settings, servers[1:]); err != nil {
		return false, err
	}
	return true, use(settings, servers[0])
}

func use(settings *apiwrite.Record, server *apiwrite.Map) error {
	if err := settings.Set("smtp_server_name", server.Get("name")); err != nil {
		return err
	}
	for _, column := range columns {
		if err := settings.Set(column, server.Get(column)); err != nil {
			return err
		}
	}
	return nil
}

const nameRequired = "Server name is required."

// InvalidNew checks the name and the template of a new server.
func InvalidNew(name, template any) *apiwrite.Errors {
	keys := make([]string, len(Presets))
	for i, p := range Presets {
		keys[i] = p.Key
	}
	return apiwrite.Input{Map: apiwrite.M("newSmtpServerName", name, "newSmtpServerTemplate", template)}.Validate(
		apiwrite.Messages{"newSmtpServerName.required": nameRequired},
		apiwrite.F("newSmtpServerName", "required|string|max:255"), apiwrite.F("newSmtpServerTemplate", "nullable|in:"+strings.Join(keys, ",")))
}

// InvalidName checks the new name of the server in use.
func InvalidName(name any) *apiwrite.Errors {
	return apiwrite.Input{Map: apiwrite.M("renamedSmtpServerName", name)}.Validate(
		apiwrite.Messages{"renamedSmtpServerName.required": nameRequired}, apiwrite.F("renamedSmtpServerName", "required|string|max:255"))
}

// Invalid checks the fields of the form for an enabled SMTP server. host has the rules for smtpHost, which differ for a team.
func Invalid(form *apiwrite.Map, host apiwrite.FieldRules) *apiwrite.Errors {
	login := loginRule(apiwrite.String(form.Get("smtpHost")))
	return apiwrite.Input{Map: form}.Validate(apiwrite.Messages{
		"smtpFromAddress.required": "From Address is required.", "smtpFromAddress.email": "Please enter a valid email address.", "smtpFromName.required": "From Name is required.",
		"smtpHost.required": "SMTP Host is required.", "smtpPort.required": "SMTP Port is required.", "smtpPort.numeric": "SMTP Port must be a number.",
		"smtpUsername.required": "This provider needs a username.", "smtpPassword.required": "This provider needs a password.",
		"smtpPassword.required_with": "Enter the password for this username.", "smtpEncryption.required": "Encryption type is required.",
	},
		apiwrite.F("smtpServerName", "nullable|string|max:255"), apiwrite.F("smtpFromAddress", "required|email"),
		apiwrite.F("smtpFromName", "required|string"), host, apiwrite.F("smtpPort", "required|numeric"),
		apiwrite.F("smtpEncryption", "required|string|in:starttls,tls,none"), apiwrite.F("smtpUsername", login, "nullable", "string"),
		apiwrite.F("smtpPassword", login, "nullable", "required_with:smtpUsername", "string"), apiwrite.F("smtpTimeout", "nullable|numeric"),
		apiwrite.F("smtpEhloDomain", "nullable|string", apiwrite.RuleFunc(apiwrite.ValidHostname)),
	)
}

// InvalidResend checks the fields of the form for Resend.
func InvalidResend(form *apiwrite.Map) *apiwrite.Errors {
	return apiwrite.Input{Map: form}.Validate(apiwrite.Messages{
		"resendApiKey.required": "Resend API Key is required.", "resendFromAddress.required": "From Address is required.",
		"resendFromAddress.email": "Please enter a valid email address.", "resendFromName.required": "From Name is required.",
	}, apiwrite.F("resendApiKey", "required|string"), apiwrite.F("resendFromAddress", "required|email"), apiwrite.F("resendFromName", "required|string"))
}
