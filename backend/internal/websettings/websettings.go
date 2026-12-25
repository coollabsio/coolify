// Package websettings serves the pages of the instance settings.
package websettings

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webform"
)

// Shell are the parts of the page frame that the settings pages also need.
type Shell struct {
	// Root is the directory of the PHP application.
	Root string
	// LatestVersion is get_latest_version_of_coolify().
	LatestVersion func(*webauth.Context) (string, error)
}

// Register adds the routes to the app.
func Register(app *webauth.App, shell Shell) {
	general := general{shell}
	app.Handle("settings.index", general.page)
	app.Handle("settings.index.save", general.save)
	app.Handle("settings.index.detect-public-ips", general.detectPublicIPs)
	app.Handle("settings.advanced", advancedPage)
	app.Handle("settings.advanced.submit", advancedSubmit)
	app.Handle("settings.advanced.instant-save", advancedInstantSave)
	app.Handle("settings.advanced.domain-connect-key.clear", advancedClearKey)
	app.Handle("settings.advanced.custom-theme", advancedTheme)
	updates := updates{shell}
	app.Handle("settings.updates", updates.page)
	app.Handle("settings.updates.save", updates.save)
	app.Handle("settings.updates.instant-save", updates.instantSave)
	app.Handle("settings.updates.check", updates.check)
	app.Handle("settings.workers", workersPage)
	app.Handle("settings.workers.failed-jobs.retry", retryFailedJob)
	app.Handle("settings.workers.failed-jobs.delete", deleteFailedJob)
	email := email{shell}
	app.Handle("settings.email", email.page)
	app.Handle("settings.email.save", email.action(email.save))
	app.Handle("settings.email.test", email.action(email.test))
	app.Handle("settings.email.smtp-server.switch", email.action(email.switchServer))
	app.Handle("settings.email.smtp-server.add", email.action(email.addServer))
	app.Handle("settings.email.smtp-server.rename", email.action(email.renameServer))
	app.Handle("settings.email.smtp-server.delete", email.action(email.deleteServer))
	app.Handle("settings.oauth", oauthPage)
	app.Handle("settings.oauth.provider", oauthPage)
	app.Handle("settings.oauth.save", oauthSave)
	app.Handle("settings.oauth.registration", oauthRegistration)
	app.Handle("settings.oauth.toggle", oauthToggle)
}

// dashboard is the answer for a user who is not an instance admin.
func dashboard(c *webauth.Context) (*webauth.Response, error) {
	return c.Redirect(c.Path("dashboard")), nil
}

// load reads the instance settings.
func load(u *apiwrite.Unit) (*apiwrite.Record, error) {
	settings, err := u.Load("instance_settings", "id=0")
	if err == nil && settings == nil {
		err = webauth.Missing("InstanceSettings")
	}
	return settings, err
}

// read runs fn with the saved instance settings.
func read(c *webauth.Context, fn func(u *apiwrite.Unit, settings *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		settings, err := load(u)
		if err != nil {
			return err
		}
		return fn(u, settings)
	})
}

// localhost is Server::findOrFail(0). It is nil on Coolify Cloud, which does not run on a server of its own.
func localhost(u *apiwrite.Unit) (*apiwrite.Record, error) {
	if u.Cloud {
		return nil, nil
	}
	server, err := u.Load("server", "id=0")
	if err == nil && server == nil {
		err = &webauth.Abort{Status: 404, Message: `No query results for model [App\Models\Server] 0`}
	}
	return server, err
}

// save stores the settings and records the names of the changed fields, never their values.
func save(u *apiwrite.Unit, settings *apiwrite.Record, event, section string) error {
	changed := settings.ChangedFields()
	if err := u.Save(settings); err != nil || len(changed) == 0 {
		return err
	}
	return u.Audit(event, apiwrite.M("team_id", nil, "resource", "instance", "section", section, "changed_fields", changed))
}

const settingsUpdated = "ui.instance.settings.updated"

// answer shows the page of a form again. An error with a text for the user becomes a toast.
func answer(c *webauth.Context, err error, success string) error {
	c.ForgetSettings()
	if err == nil {
		if success != "" {
			webform.Toast(c, "success", success)
		}
		return nil
	}
	text, ok := webform.Message(err)
	if !ok {
		return err
	}
	webform.Toast(c, "error", text)
	return nil
}

// fields copies columns to props.
func fields(settings *apiwrite.Record, names ...string) inertia.Props {
	out := inertia.Props{}
	for _, name := range names {
		out = out.With(name, settings.Get(name))
	}
	return out
}
