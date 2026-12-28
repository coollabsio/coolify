package resources

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// HealthCheck is the section "Healthcheck" of an application, and DatabaseHealthCheck that of a database.
var (
	HealthCheck         = Section{Component: "HealthCheck", Props: healthCheckProps}
	DatabaseHealthCheck = Section{Component: "DatabaseHealthCheck", Props: databaseHealthCheckProps}
)

// SaveHealthCheck saves the form of an application.
func SaveHealthCheck(p *Page) (*webauth.Response, error) { return saveHealthCheck(p, false) }

// ToggleHealthCheck turns the healthcheck of an application on or off.
func ToggleHealthCheck(p *Page) (*webauth.Response, error) { return saveHealthCheck(p, true) }

// SaveDatabaseHealthCheck saves the form of a database.
func SaveDatabaseHealthCheck(p *Page) (*webauth.Response, error) {
	return saveDatabaseHealthCheck(p, false)
}

// ToggleDatabaseHealthCheck turns the healthcheck of a database on or off.
func ToggleDatabaseHealthCheck(p *Page) (*webauth.Response, error) {
	return saveDatabaseHealthCheck(p, true)
}

// checkField is one field of a health check form: its column and its rules.
type checkField struct {
	name, column string
	rules        []any
}

var databaseChecks = []checkField{
	{"healthCheckEnabled", "health_check_enabled", []any{"required|boolean"}},
	{"healthCheckInterval", "health_check_interval", []any{"required|integer|min:1"}},
	{"healthCheckTimeout", "health_check_timeout", []any{"required|integer|min:1"}},
	{"healthCheckRetries", "health_check_retries", []any{"required|integer|min:1"}},
	{"healthCheckStartPeriod", "health_check_start_period", []any{"required|integer|min:0"}},
}

// Fields of SaveResourceHealthCheck::FIELDS.
var applicationChecks = []checkField{
	{"healthCheckEnabled", "health_check_enabled", []any{"required|boolean"}},
	{"healthCheckType", "health_check_type", []any{"required|string|in:http,cmd"}},
	{"healthCheckCommand", "health_check_command", []any{"nullable|string|max:1000", `regex:/^[a-zA-Z0-9 \-_.\/:=@,+]+$/`}},
	{"healthCheckMethod", "health_check_method", []any{"required|string|in:GET,HEAD,POST,OPTIONS"}},
	{"healthCheckScheme", "health_check_scheme", []any{"required|string|in:http,https"}},
	{"healthCheckHost", "health_check_host", []any{"required|string", apiwrite.RuleFunc(checkHost)}},
	{"healthCheckPort", "health_check_port", []any{"nullable|integer|min:1|max:65535"}},
	{"healthCheckPath", "health_check_path", []any{"required|string", `regex:#^[a-zA-Z0-9/\-_.~%,;]+$#`}},
	{"healthCheckReturnCode", "health_check_return_code", []any{"required|integer|between:100,599"}},
	{"healthCheckResponseText", "health_check_response_text", []any{"nullable|string|max:255", `not_regex:/[\x00-\x1F\x7F]/`}},
	{"healthCheckInterval", "health_check_interval", []any{"required|integer|min:1"}},
	{"healthCheckTimeout", "health_check_timeout", []any{"required|integer|min:1"}},
	{"healthCheckRetries", "health_check_retries", []any{"required|integer|min:1"}},
	{"healthCheckStartPeriod", "health_check_start_period", []any{"required|integer"}},
	{"customHealthcheckFound", "custom_healthcheck_found", []any{"required|boolean"}},
}

// The order of SaveResourceHealthCheck::validationRules(), which decides the first message.
var applicationCheckOrder = []int{0, 1, 2, 7, 6, 5, 3, 8, 4, 9, 10, 11, 12, 13, 14}

func checkHost(_ *apiwrite.Validation, _ string, value any) []string {
	if application.ValidHealthCheckHost(value) {
		return nil
	}
	return []string{"The health check host must be a hostname, an IPv4 address, or an IPv6 address."}
}

func (p *Page) checkForm(fields []checkField) inertia.Props {
	form := inertia.Props{}
	for _, field := range fields {
		form = append(form, inertia.Prop{Name: field.name, Value: p.Record.Get(field.column)})
	}
	return form
}

func (p *Page) checkURLs() inertia.Props {
	return inertia.P("save", p.Link("healthcheck.save"), "toggle", p.Link("healthcheck.toggle"))
}

func healthCheckProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	source := "Dockerfile"
	if p.Record.Text("build_pack") == "dockerimage" {
		source = "image"
	}
	form := p.checkForm(applicationChecks)
	for i := range form {
		switch form[i].Name {
		case "healthCheckType":
			if form[i].Value == nil {
				form[i].Value = "http"
			}
		case "healthCheckCommand", "healthCheckResponseText":
			if !p.CanIgnoringFile() {
				form[i].Value = nil
			}
		}
	}
	return inertia.P("canUpdate", update, "healthcheckSource", source, "form", form, "urls", p.checkURLs()), nil
}

func databaseHealthCheckProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	return inertia.P("canUpdate", update, "form", p.checkForm(databaseChecks), "urls", p.checkURLs()), err
}

// checked validates the form and sets the columns. refused is the answer with the messages of a wrong form. enabled is the
// value that the form had before a toggle.
func (p *Page) checked(fields []checkField, order []int, toggle bool) (enabled bool, refused *webauth.Response, err error) {
	in, values := p.Form(), apiwrite.M()
	rules := []apiwrite.FieldRules{}
	for _, field := range fields {
		values.Set(field.name, in.Get(field.name))
	}
	for i := range fields {
		if order != nil {
			i = order[i]
		}
		rules = append(rules, apiwrite.F(fields[i].name, fields[i].rules...))
	}
	form := apiwrite.Input{Map: values}
	enabled = form.Boolean("healthCheckEnabled", false)
	if toggle {
		values.Set("healthCheckEnabled", !enabled)
	}
	if errs := form.Validate(nil, rules...); errs.Any() {
		messages := inertia.Props{}
		for _, field := range errs.Fields() {
			messages = append(messages, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
		}
		refused, err = Toasts(p.Context, inertia.P("fieldErrors", messages), Toast{"error", "Error", phpvalue.EscapeHTML(errs.Summary())})
		return enabled, refused, err
	}
	for _, field := range fields {
		value := values.Get(field.name)
		switch kind := field.rules[0].(string); {
		case strings.Contains(kind, "boolean"):
			value = form.Boolean(field.name, false)
		case strings.Contains(kind, "integer") && value != nil:
			value = apiwrite.Int(value)
		}
		if err := p.set(p.Record, field.column, value); err != nil {
			return enabled, nil, err
		}
	}
	return enabled, nil, p.save(p.Record)
}

func saveHealthCheck(p *Page, toggle bool) (*webauth.Response, error) {
	was, refused, err := p.checked(applicationChecks, applicationCheckOrder, toggle)
	if err != nil || refused != nil {
		return refused, err
	}
	if !toggle {
		return Success(p.Context, "Healthcheck updated.")
	}
	if was {
		return Success(p.Context, "Healthcheck disabled.")
	}
	status, err := p.status()
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(status, "running") {
		return Toasts(p.Context, nil, Toast{"info", "Info", "Healthcheck has been enabled. A restart is required to apply the new settings."})
	}
	return Success(p.Context, "Healthcheck enabled.")
}

func saveDatabaseHealthCheck(p *Page, toggle bool) (*webauth.Response, error) {
	was, refused, err := p.checked(databaseChecks, nil, toggle)
	if err != nil || refused != nil {
		return refused, err
	}
	if p.Record.Raw("config_hash") == nil {
		if _, err := p.configurationChanged(true); err != nil {
			return nil, err
		}
	}
	text := "Healthcheck updated."
	if toggle {
		if text = "Healthcheck enabled."; was {
			text = "Healthcheck disabled."
		}
	}
	return Success(p.Context, text+" Restart the database to apply the changes.")
}
