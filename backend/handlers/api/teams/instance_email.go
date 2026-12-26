package teams

import (
	"errors"

	"app/internal/apiwrite"
)

// UpdateInstanceEmail is InstanceEmailSettingsController::update().
func UpdateInstanceEmail(c *apiwrite.Call) (*apiwrite.Response, error) {
	settings, err := c.Load("instance_settings", "id=0")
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
	changed := []string{}
	for _, rule := range rules {
		if !in.Has(rule.Name) {
			continue
		}
		changed = append(changed, rule.Name)
		if err := settings.Set(rule.Name, in.Get(rule.Name)); err != nil {
			return nil, err
		}
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit("api.settings.email.updated", apiwrite.M("changed_fields", changed)); err != nil {
		return nil, err
	}
	body, err := readSettings(c.Ctx, c.Tx, "/api/v1/settings/email", 0, c.P.Sensitive)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}
