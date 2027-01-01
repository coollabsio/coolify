package settings

import (
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/instancesettings"
	"app/internal/instanceupdate"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// deps are the parts that code of background jobs needs.
func deps(c *webauth.Context) *live.Deps {
	service := c.Acting()
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: c.App.DB, Redis: c.App.Redis, CachePrefix: c.App.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: c.App.Crypt, Now: c.App.Now, Instance: live.Instance{Version: c.App.Version, Cloud: c.Cloud(), Root: webshell.Directories.Root}}
}

// Updates shows the update settings.
func Updates(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	return showUpdates(c, nil, nil)
}

func showUpdates(c *webauth.Context, errs, values inertia.Props) (*webauth.Response, error) {
	var form inertia.Props
	err := read(c, func(_ *apiwrite.Unit, settings *models.InstanceSettings) error {
		registry := settings.DockerRegistryURL
		if !phpvalue.Truthy(registry) {
			registry = "docker.io"
		}
		form = inertia.P(
			"auto_update_frequency", apiwrite.TranslateCron(settings.AutoUpdateFrequency),
			"update_check_frequency", apiwrite.TranslateCron(settings.UpdateCheckFrequency),
			"is_auto_update_enabled", settings.IsAutoUpdateEnabled,
			"docker_registry_url", registry, "update_channel", settings.UpdateChannel, "update_custom_tag", settings.UpdateCustomTag,
		)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if values == nil {
		values = inertia.Props{}
	}
	props := inertia.P(
		"title", "Update Settings | Coolify", "settings", form, "autoUpdateLocked", config.Get().AutoUpdate != nil,
		"fullUpgrade", inertia.Lazy(func() (any, error) { return fullUpgrade(c) }),
		"postgres", inertia.Lazy(func() (any, error) {
			postgres, err := webshell.InstancePostgres(c)
			return postgres.Props(), err
		}),
		"urls", inertia.P("save", c.Path("settings.updates.save"), "instantSave", c.Path("settings.updates.instant-save"), "check", c.Path("settings.updates.check")),
		"fieldValues", values,
	)
	if errs != nil {
		props = props.With("errors", errs)
	}
	return c.Render("Settings/Updates", props)
}

// fullUpgrade is CheckCoolifyUpgrade::run(true). It takes back the flag of a version that is not newer.
func fullUpgrade(c *webauth.Context) (any, error) {
	latest, err := latestVersion(c)
	if err != nil {
		return nil, err
	}
	dev, available, channel := c.App.Env == "local", true, ""
	err = read(c, func(u *apiwrite.Unit, settings *models.InstanceSettings) error {
		channel = settings.UpdateChannel
		switch {
		case dev:
			return nil
		case channel == "custom":
			latest = phpvalue.OrEmpty(settings.UpdateCustomTag)
			available = latest != ""
			return nil
		}
		newer, flagged := phpvalue.CompareVersions(latest, c.App.Version) > 0, settings.NewVersionAvailable
		available = newer && flagged
		if !flagged || newer {
			return nil
		}
		return models.Update(u.Ctx, settings, apiwrite.M("new_version_available", false))
	})
	return inertia.P("currentVersion", c.App.Version, "latestVersion", latest, "devMode", dev, "updateChannel", channel, "isUpgradeAvailable", available,
		"statusUrl", c.Path("shell.upgrade.status"), "startUrl", c.Path("shell.upgrade.start"), "settingsUrl", c.Path("settings.updates")), err
}

var updateRules = []apiwrite.FieldRules{
	apiwrite.F("docker_registry_url", "required|string|in:docker.io,ghcr.io"),
	apiwrite.F("update_channel", "required|string|in:stable,preview,nightly,custom"),
	apiwrite.F("update_custom_tag", "nullable", "required_if:update_channel,custom", "string", "max:128", `regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]*$/`),
}

// updatesInput are the submitted fields with their types. A missing or wrong field is empty, so it fails the validation.
func updatesInput(c *webauth.Context) apiwrite.Input {
	in, out := c.Form(), apiwrite.M()
	for _, field := range []string{"auto_update_frequency", "update_check_frequency", "docker_registry_url", "update_channel"} {
		text, _ := in.Get(field).(string)
		out.Set(field, text)
	}
	out.Set("is_auto_update_enabled", in.Boolean("is_auto_update_enabled", false))
	var tag any
	if text, ok := in.Get("update_custom_tag").(string); ok && text != "" {
		tag = text
	}
	out.Set("update_custom_tag", tag)
	return apiwrite.Input{Map: out}
}

func firstMessages(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = out.With(field, errs.FirstOf(field))
	}
	return out
}

// SaveUpdates is the Save button of the update settings.
func SaveUpdates(c *webauth.Context) (*webauth.Response, error) { return changeUpdates(c, true) }

// InstantSaveUpdates saves the update settings after a change of one field.
func InstantSaveUpdates(c *webauth.Context) (*webauth.Response, error) {
	return changeUpdates(c, false)
}

// changeUpdates saves the form. The Save button also checks the schedules and writes the proxy routes of the dashboard.
func changeUpdates(c *webauth.Context, submit bool) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	if err := c.Write(func(u *apiwrite.Unit) error { _, err := localhost(u); return err }); err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("settings.updates"))
	in := updatesInput(c)
	if submit {
		rules := append([]apiwrite.FieldRules{apiwrite.F("auto_update_frequency", "string"), apiwrite.F("update_check_frequency", "string|required"), apiwrite.F("is_auto_update_enabled", "boolean")}, updateRules...)
		if errs := in.Validate(nil, rules...); errs.Any() {
			return showUpdates(c, firstMessages(errs), nil)
		}
		if text := in.Text("auto_update_frequency"); in.Get("is_auto_update_enabled") == true && !apiwrite.ValidateCron(text) {
			webshell.FlashToast(c, webshell.Toast("error", "Invalid Cron / Human expression for Auto Update Frequency."))
			var values inertia.Props
			if !phpvalue.Truthy(text) {
				values = inertia.P("auto_update_frequency", apiwrite.RandomAutoUpdateFrequency())
			}
			return showUpdates(c, nil, values)
		}
		if text := in.Text("update_check_frequency"); !apiwrite.ValidateCron(text) {
			webshell.FlashToast(c, webshell.Toast("error", "Invalid Cron / Human expression for Update Check Frequency."))
			var values inertia.Props
			if !phpvalue.Truthy(text) {
				values = inertia.P("update_check_frequency", "0 * * * *")
			}
			return showUpdates(c, nil, values)
		}
	}
	var invalid *apiwrite.Errors
	err := change(c, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		var rules []apiwrite.FieldRules
		if settings.Get("is_auto_update_enabled") == true {
			rules = append(rules, apiwrite.F("auto_update_frequency", "required|string"))
		}
		if invalid = in.Validate(nil, append(rules, updateRules...)...); invalid.Any() {
			return errNothing
		}
		if err := storeUpdates(c, u, settings, in); err != nil || !submit {
			return err
		}
		return applyDashboardAddress(u)
	})
	if invalid != nil && invalid.Any() {
		return showUpdates(c, firstMessages(invalid), nil)
	}
	if err := answer(c, err, "Settings updated!"); err != nil {
		return nil, err
	}
	return showUpdates(c, nil, nil)
}

// storeUpdates is SaveUpdateSettings::handle().
func storeUpdates(c *webauth.Context, u *apiwrite.Unit, settings *apiwrite.Record, in apiwrite.Input) error {
	for _, field := range []string{"auto_update_frequency", "update_check_frequency", "is_auto_update_enabled", "docker_registry_url"} {
		if err := settings.Set(field, in.Get(field)); err != nil {
			return err
		}
	}
	if err := instancesettings.SwitchChannel(settings, in.Text("update_channel")); err != nil {
		return err
	}
	if err := settings.Set("update_custom_tag", in.Get("update_custom_tag")); err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	if !u.Cloud {
		server, err := remote.LoadServer(u.Ctx, u.DB, 0)
		if err != nil {
			return err
		}
		if _, err := u.Remote.Run(u.Ctx, server, registryCommands(in.Text("docker_registry_url")), remote.Opts{}); err != nil {
			if u.Ctx.Err() != nil {
				return u.Ctx.Err()
			}
			return webauth.Refusal("Failed to sync REGISTRY_URL to .env. Settings were not saved.")
		}
	}
	dirty, changed := settings.Dirty(), settings.ChangedFields()
	if err := u.Save(settings); err != nil {
		return err
	}
	if slices.Contains(dirty, "update_channel") || slices.Contains(dirty, "update_custom_tag") {
		if err := u.Commit(); err != nil {
			return err
		}
		d := deps(c)
		if err := d.Redis.Del(u.Ctx, d.CachePrefix+"coolify:versions").Err(); err != nil {
			return err
		}
		if err := instanceupdate.Check(u.Ctx, d, 1); err != nil {
			return err
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return u.Audit(settingsUpdated, apiwrite.M("team_id", nil, "resource", "instance", "section", "updates", "changed_fields", changed))
}

// registryCommands writes REGISTRY_URL to the .env of the instance. One command for each line, because the sudo parser of
// other users adds sudo only to the start of a line.
func registryCommands(registry string) []string {
	const file = "/data/coolify/source/.env"
	return []string{
		"if grep -q '^REGISTRY_URL=' " + file + "; then",
		"    sed -i " + remote.Quote("s|^REGISTRY_URL=.*|REGISTRY_URL="+registry+"|") + " " + file,
		"else",
		`    printf '%s\n' ` + remote.Quote("REGISTRY_URL="+registry) + " | tee -a " + file + " > /dev/null",
		"fi",
	}
}

// CheckForUpdates looks for a new version now.
func CheckForUpdates(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	if err := c.Write(func(u *apiwrite.Unit) error { _, err := localhost(u); return err }); err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("settings.updates"))
	done, err := instanceupdate.CheckNow(c, deps(c), 1)
	if err != nil {
		return nil, err
	}
	c.ForgetSettings()
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	switch {
	case !done:
		webshell.FlashToast(c, webshell.Toast("error", "Could not check for updates. Try again later."))
	case settings.NewVersionAvailable:
		webshell.FlashToast(c, webshell.Toast("success", "New version available!"))
	default:
		webshell.FlashToast(c, webshell.Toast("success", "No new version available."))
	}
	return showUpdates(c, nil, nil)
}
