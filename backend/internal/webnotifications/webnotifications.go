// Package webnotifications serves the notification pages of a team.
package webnotifications

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/webauth"
	"app/internal/webform"
)

// pages are what the handlers need from the process.
type pages struct {
	jobs func(*webauth.Context) *live.Deps
}

// Register adds the routes to the app. jobs gives the dependencies for messages that are sent at once.
func Register(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	p := pages{jobs}
	for _, channel := range channels {
		app.Handle("notifications."+channel.key, func(c *webauth.Context) (*webauth.Response, error) { return channel.show(c, nil) })
	}
	app.Handle("notifications.channel.save", p.saveChannel)
	app.Handle("notifications.channel.enabled", p.toggleChannel)
	app.Handle("notifications.channel.event", p.toggleChannelEvent)
	app.Handle("notifications.channel.test", p.testChannel)
	app.Handle("notifications.discord.ping", p.togglePing)
	app.Handle("notifications.email", func(c *webauth.Context) (*webauth.Response, error) { return showEmail(c, nil, false, false) })
	app.Handle("notifications.email.save", p.saveEmail)
	app.Handle("notifications.email.instant-save", p.instantSaveEmail)
	app.Handle("notifications.email.commit-details", p.saveCommitDetails)
	app.Handle("notifications.email.event", p.toggleEmailEvent)
	app.Handle("notifications.email.test", p.testEmail)
	app.Handle("notifications.email.smtp-server.switch", p.switchServer)
	app.Handle("notifications.email.smtp-server.add", p.addServer)
	app.Handle("notifications.email.smtp-server.rename", p.renameServer)
	app.Handle("notifications.email.smtp-server.delete", p.deleteServer)
}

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
