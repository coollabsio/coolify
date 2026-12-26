// Package notifications serves the notification pages of a team.
package notifications

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/internal/webform"
)

// read runs fn with the settings of a channel of the session team. Every member of the team can see them.
func read(c *webauth.Context, channel string, fn func(u *apiwrite.Unit, settings *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		settings, err := u.Load(channel+"_notification_settings", "team_id=$1", c.Team.ID)
		if err != nil {
			return err
		}
		if settings == nil {
			return webauth.Forbidden
		}
		return fn(u, settings)
	})
}

// change is read for a user who can update the settings.
func change(c *webauth.Context, channel string, fn func(u *apiwrite.Unit, settings *apiwrite.Record) error) error {
	return read(c, channel, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		return fn(u, settings)
	})
}

// save is SaveNotificationSettings::handle(). The audit log has the names of the changed columns without the secret ones.
func save(c *webauth.Context, u *apiwrite.Unit, settings *apiwrite.Record, channel string, secret ...string) error {
	changed := settings.Dirty()
	if err := u.Save(settings); err != nil || len(changed) == 0 {
		return err
	}
	shown := slices.DeleteFunc(changed, func(column string) bool { return slices.Contains(secret, column) })
	return u.Audit("ui.notifications."+channel+".updated", apiwrite.M("team_id", c.Team.ID, "changed_fields", append([]string{}, shown...)))
}

func refused(errs *apiwrite.Errors) error {
	if errs != nil && errs.Any() {
		return webform.Refusal(errs.Summary())
	}
	return nil
}

func emptyToNil(value any) any {
	if value == "" {
		return nil
	}
	return value
}
