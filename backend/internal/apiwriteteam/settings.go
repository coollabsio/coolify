package apiwriteteam

import (
	"errors"
	"time"

	"app/internal/apinotifications"
	"app/internal/apiwrite"
	"app/internal/metadata"
	"app/internal/outbound"
)

// UpdateTeam is TeamController::update_current_team().
func UpdateTeam(c *apiwrite.Call) (*apiwrite.Response, error) {
	team, err := c.Load("team", "id=$1", c.P.TeamID)
	if err != nil {
		return nil, err
	}
	if team == nil {
		return nil, apiwrite.NotFound("Team")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("is_build_server_fallback_enabled", "required_without:scan_images_on_new_servers|boolean"),
		apiwrite.F("scan_images_on_new_servers", "required_without:is_build_server_fallback_enabled|boolean"),
	).Extra(in, "is_build_server_fallback_enabled", "scan_images_on_new_servers")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	for _, field := range []string{"is_build_server_fallback_enabled", "scan_images_on_new_servers"} {
		if in.Has(field) {
			if err := team.Set(field, in.Get(field)); err != nil {
				return nil, err
			}
		}
	}
	if err := c.Save(team); err != nil {
		return nil, err
	}
	body, err := metadata.TokenTeam(c.Ctx, c.Tx, c.P)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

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
	body, err := apinotifications.Read(c.Ctx, c.Tx, "/api/v1/settings/email", 0, c.P.Sensitive)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

// InstanceSwitch changes one instance setting: disable_api(), enable_mcp() and
// disable_mcp() of OtherController.
type InstanceSwitch struct {
	Field        string
	Value        bool
	Event        string // The audit event after a change.
	DeniedEvent  string
	Done, Denied string
}

func (s InstanceSwitch) Handle(c *apiwrite.Call) (*apiwrite.Response, error) {
	// getTeamIdFromToken() is text, and PHP writes it so to the audit metadata.
	team := func() *apiwrite.Map { return apiwrite.M("team_id", apiwrite.String(c.P.TeamID)) }
	if c.P.TeamID != 0 || !c.P.Admin {
		if err := c.Audit(s.DeniedEvent, team(), "warning"); err != nil {
			return nil, err
		}
		return apiwrite.Message(403, s.Denied)
	}
	settings, err := c.Load("instance_settings", "id=0")
	if err != nil {
		return nil, err
	}
	if err := settings.Set(s.Field, s.Value); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit(s.Event, team()); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, s.Done)
}

// Feedback is OtherController::feedback(). webhook is
// config('constants.webhooks.feedback_discord_webhook').
func Feedback(webhook string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		if errs := in.Validate(nil, apiwrite.F("content", "required|string|min:10|max:2000")); errs.Any() {
			return nil, apiwrite.Fail(422, apiwrite.M("message", errs.Summary(), "errors", errs))
		}
		if webhook != "" {
			if err := c.Commit(); err != nil {
				return nil, err
			}
			response, err := c.HTTP.Do(c.Ctx, outbound.Request{
				Method: "POST", URL: webhook, Timeout: 5 * time.Second,
				JSON: apiwrite.M("content", in.Get("content"), "allowed_mentions", apiwrite.M("parse", []any{})),
			})
			var connection *outbound.ConnectionError
			if err != nil && !errors.As(err, &connection) {
				return nil, err
			}
			if err != nil || !response.Successful() {
				return nil, apiwrite.FailMessage(502, "Feedback could not be delivered.")
			}
		}
		return apiwrite.Message(200, "Feedback sent.")
	}
}
