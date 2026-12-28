// Package settings serves the pages of the instance settings.
package settings

import (
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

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
func localhost(u *apiwrite.Unit) (*models.Server, error) {
	if u.Cloud {
		return nil, nil
	}
	server, err := models.Load[models.Server](u.Ctx, "id=0")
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

// latestVersion is get_latest_version_of_coolify().
func latestVersion(c *webauth.Context) (string, error) {
	settings, err := c.Settings()
	if err != nil {
		return "", err
	}
	return webshell.Shell{Files: webshell.Directories}.LatestVersion(c, settings)
}
