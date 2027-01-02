package teams

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/smtpservers"
	"app/models"
)

// UpdateInstanceEmail is InstanceEmailSettingsController::update().
func UpdateInstanceEmail(c *apiwrite.Call) (*apiwrite.Response, error) {
	settings, err := models.Load[models.InstanceSettings](c.Ctx, "id=0")
	if err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, errors.New("no instance settings")
	}
	if c.P.TeamID != 0 {
		return nil, apiwrite.FailMessage(403, "Instance email settings require a root-team API token.")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	var rules []apiwrite.FieldRules
	for _, rule := range smtpRules(c) {
		switch rule.Name {
		case "smtp_recipients":
			continue
		case "smtp_host": // An instance admin can use any host.
			rule = apiwrite.F("smtp_host", short)
		case "smtp_from_name":
			rules = append(rules, rule, apiwrite.F("notification_from_address", email))
			rule = apiwrite.F("notification_from_name", short)
		}
		rules = append(rules, rule)
	}
	in := c.JSONFields()
	if errs := in.Validate(apiwrite.APIMessages(nil), rules...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	changed, changes := []string{}, apiwrite.M()
	for _, rule := range rules {
		if !in.Has(rule.Name) {
			continue
		}
		changed = append(changed, rule.Name)
		changes.Set(rule.Name, in.Get(rule.Name))
	}
	record, err := models.Record(c.Ctx, settings)
	if err != nil {
		return nil, err
	}
	if err := record.Fill(changes); err != nil {
		return nil, err
	}
	if err := selectProvider(record, in); err != nil {
		return nil, err
	}
	if errs := validateInstanceProvider(record); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if err := c.Save(record); err != nil {
		return nil, err
	}
	if err := c.Audit("api.settings.email.updated", apiwrite.M("changed_fields", changed)); err != nil {
		return nil, err
	}
	body, err := instanceEmail.read(c.Ctx, c.Tx, 0, c.P.Sensitive)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

func validateInstanceProvider(settings *apiwrite.Record) *apiwrite.Errors {
	errs := apiwrite.NewErrors()
	prefix := "smtp_"
	if !apiwrite.Bool(settings.Get("smtp_enabled")) {
		if !apiwrite.Bool(settings.Get("resend_enabled")) {
			return errs
		}
		prefix = "resend_"
	}
	dirty := settings.Dirty()
	if !slices.ContainsFunc(dirty, func(field string) bool { return strings.HasPrefix(field, prefix) }) {
		return errs
	}
	form, columns := apiwrite.M(), map[string]string{}
	for _, name := range settings.Fields() {
		if !strings.HasPrefix(name, prefix) || name == "smtp_servers" {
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

	var invalid *apiwrite.Errors
	if prefix == "smtp_" {
		invalid = smtpservers.Invalid(form, apiwrite.F("smtpHost", "required|string"))
	} else {
		invalid = smtpservers.InvalidResend(form)
	}
	invalid.All(func(property, message string) { errs.Add(columns[property], message) })
	return errs
}
