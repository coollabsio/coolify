package webserverops

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/serverupdates"
	"app/internal/webauth"
	"app/internal/webservers"
)

const (
	managedElsewhere = "This server is managed by another Coolify instance."
	notReady         = "Server is not reachable or not ready."
	patchCheckMark   = "server-patch-check-running:"
	rebootDelay      = 5 * time.Minute
)

// jsonColumn decodes a JSON column of the settings. It returns nil for anything but an object.
func jsonColumn(s *webservers.Server, name string) *apiwrite.Map {
	if object, ok := s.Settings.Get(name).(*apiwrite.Map); ok {
		return object
	}
	value, err := apiwrite.Decode([]byte(s.Setting(name)))
	if err != nil {
		return nil
	}
	object, _ := value.(*apiwrite.Map)
	return object
}

func updatesOf(result *apiwrite.Map, name string) []*apiwrite.Map {
	out := []*apiwrite.Map{}
	list, _ := result.Get(name).([]any)
	for _, item := range list {
		if update, ok := item.(*apiwrite.Map); ok {
			out = append(out, update)
		}
	}
	return out
}

func patchesPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	return renderPatches(c, s)
}

// renderPatches is ServerSecurityPatchesController::show().
func renderPatches(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	patch, err := patchState(c, s)
	if err != nil {
		return nil, err
	}
	at := any("03:00")
	if saved := s.Settings.Get("auto_security_updates_time"); saved != nil {
		at = saved
	}
	path := func(route string) string { return serverPath(c, s, "server.security.patches."+route) }
	return webservers.Render(c, s, "server.security.patches", "Server/SecurityPatches", inertia.P("title", titled(s, "Patching"),
		"functional", s.Functional(), "serverName", s.Name, "canUpdate", s.Admin(c), "isDev", c.App.Env == "local", "patch", patch,
		"form", inertia.P("patchCheckFrequency", s.Setting("patch_check_frequency"), "autoSecurityUpdatesTime", at),
		"riskLabels", inertia.P("docker", "Restarts Docker and the running containers", "kernel", "Needs a reboot to apply", "system", "Restarts core system services"),
		"heldReasonLabels", inertia.P("phased", "Phased rollout", "held", "Held"),
		"urls", inertia.P("save", path("save"), "state", path("state"), "check", path("check"), "autoUpdates", path("auto-updates"),
			"autoUpdatesLog", path("auto-updates.log"), "update", path("update"), "removeUnused", path("remove-unused"), "reboot", path("reboot"),
			"testEmail", path("test-email"), "notifications", c.Path("notifications.email"))))
}

func filledText(value any) any {
	if apiwrite.Blank(value) {
		return nil
	}
	return apiwrite.String(value)
}

// patchState is ServerSecurityPatchesController::patchState(): the result of the last check.
func patchState(c *webauth.Context, s *webservers.Server) (inertia.Props, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	_, checking, err := env.Cache.Get(c, patchCheckMark+s.UUID)
	if err != nil {
		return nil, err
	}
	var checked any
	if at := s.Settings.Get("patch_checked_at"); at != nil {
		moment := webservers.Time(at)
		checked = inertia.P("human", phptime.Ago(moment, c.App.Now()), "exact", moment.UTC().Format(time.DateTime))
	}
	result := jsonColumn(s, "patch_check_result")
	updates := updatesOf(result, "updates")
	rank := func(first bool) int {
		if first {
			return 0
		}
		return 1
	}
	byName := func(a, b *apiwrite.Map) int {
		return phpvalue.Compare(apiwrite.String(a.Get("package")), apiwrite.String(b.Get("package")))
	}
	slices.SortStableFunc(updates, func(a, b *apiwrite.Map) int {
		return cmp.Or(rank(apiwrite.Bool(a.Get("security")))-rank(apiwrite.Bool(b.Get("security"))),
			rank(!apiwrite.Blank(a.Get("risk")))-rank(!apiwrite.Blank(b.Get("risk"))), byName(a, b))
	})
	rows, held := []inertia.Props{}, []inertia.Props{}
	text := func(update *apiwrite.Map, name string) string { return apiwrite.String(update.Get(name)) }
	for _, update := range updates {
		rows = append(rows, inertia.P("package", text(update, "package"), "architecture", text(update, "architecture"), "newVersion", text(update, "new_version"),
			"currentVersion", update.Get("current_version"), "security", apiwrite.Bool(update.Get("security")), "risk", filledText(update.Get("risk"))))
	}
	waiting := updatesOf(result, "held_updates")
	slices.SortStableFunc(waiting, byName)
	for _, update := range waiting {
		held = append(held, inertia.P("package", text(update, "package"), "architecture", text(update, "architecture"), "newVersion", text(update, "new_version"),
			"currentVersion", text(update, "current_version"), "heldReason", update.Get("held_reason")))
	}
	manager := result.Get("package_manager")
	automatic := s.Is("is_auto_security_updates_enabled")
	var last any
	if run := jsonColumn(s, "auto_security_updates_last_run"); automatic && !apiwrite.Blank(run.Get("started_at")) {
		packages, _ := run.Get("packages").([]any)
		last = inertia.P("startedAt", text(run, "started_at"), "failed", apiwrite.Bool(run.Get("failed")), "packages", len(packages))
	}
	return inertia.P("checking", checking, "error", s.Settings.Get("patch_check_error"), "checkedAt", checked, "updates", rows, "heldUpdates", held,
		"packageManager", manager, "securityUpdates", result.Get("security_updates"), "rebootRequired", result.Get("reboot_required") == true,
		"newerRelease", filledText(result.Get("newer_release")), "fullUpgradeOnly", serverupdates.FullUpgradeOnly(manager),
		"autoUpdatesSupported", serverupdates.Automatic(manager), "removeUnusedSupported", serverupdates.CleanupCommands(manager) != nil,
		"autoSecurityUpdates", automatic, "lastAutoRun", last), nil
}

// patchesState is ServerSecurityPatchesController::state(), which the page polls.
func patchesState(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	patch, err := patchState(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("patch", patch))
}

// validFrequency is SaveServerPatchSettings::isValidPatchCheckFrequency(): a schedule that runs at most once per hour.
func validFrequency(frequency string, now time.Time) (bool, error) {
	if !apiwrite.ValidateCron(frequency) {
		return false, nil
	}
	cron, err := schedule.Parse(frequency)
	if err != nil {
		return false, refusal(err.Error())
	}
	var previous time.Time
	at := now.UTC()
	for range 5 {
		if at, err = cron.Next(at); err != nil {
			return false, refusal("Impossible CRON expression")
		}
		if !previous.IsZero() && at.Sub(previous) < time.Hour {
			return false, nil
		}
		previous = at
	}
	return true, nil
}

const invalidUpdateTime = "Invalid time. Use the 24-hour format HH:MM, for example 03:00."

// patchesSave is ServerSecurityPatchesController::save().
func patchesSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("patchCheckFrequency", "nullable", "string", "max:255"),
		apiwrite.F("autoSecurityUpdatesTime", "nullable", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := savePatchSettings(c, s, phpvalue.Trim(in.Text("patchCheckFrequency")), phpvalue.Trim(in.Text("autoSecurityUpdatesTime"))); err == nil {
		flashToast(c, "success", "Patch settings saved.")
	} else if text, ok := messageOf(err); ok {
		flashToast(c, "error", escape(text))
	} else {
		return nil, err
	}
	webservers.RenderAs(c, s, "server.security.patches")
	if s, err = webservers.Load(c, c.App.DB, s.ID); err != nil {
		return nil, err
	}
	return renderPatches(c, s)
}

func savePatchSettings(c *webauth.Context, s *webservers.Server, frequency, at string) error {
	if frequency != "" {
		valid, err := validFrequency(frequency, c.App.Now())
		if err != nil {
			return err
		}
		if !valid {
			return refusal("Invalid check frequency. Use a cron expression or a preset (daily, weekly, monthly) that runs at most once per hour.")
		}
	}
	if !serverupdates.ValidTime(at) {
		return refusal(invalidUpdateTime)
	}
	if s.Is("is_auto_security_updates_enabled") && at != s.Setting("auto_security_updates_time") {
		if err := applySecurityUpdates(c, s, true, at); err != nil {
			return err
		}
	}
	return s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		var schedule any
		if frequency != "" {
			schedule = frequency
		}
		if err := settings.Set("patch_check_frequency", schedule); err != nil {
			return err
		}
		if err := settings.Set("auto_security_updates_time", at); err != nil {
			return err
		}
		changed := settings.ChangedFields()
		if err := u.Save(settings); err != nil || len(changed) == 0 {
			return err
		}
		return u.Audit("ui.server.patch_settings_updated", webservers.AuditContext(server, "changed_fields", changed))
	})
}

// auditPatching writes an audit entry outside another change. A failed action has the level error.
func auditPatching(c *webauth.Context, s *webservers.Server, action string, failed bool, more ...any) error {
	level := "info"
	if failed {
		level = "error"
	}
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		return u.Audit("ui.server."+action, webservers.AuditContext(server, more...), level)
	})
}

// applySecurityUpdates is SaveServerPatchSettings::applyAutomaticSecurityUpdates().
func applySecurityUpdates(c *webauth.Context, s *webservers.Server, enabled bool, at string) error {
	if s.IsTransferredAway() {
		return refusal(managedElsewhere)
	}
	manager := jsonColumn(s, "patch_check_result").Get("package_manager")
	if !serverupdates.Automatic(manager) {
		return refusal(`Automatic security updates are supported only on Debian, Ubuntu, and RHEL-family servers. Run "Check for updates" first, so Coolify knows the package manager.`)
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return err
	}
	context := []any{"enabled", enabled, "time", at, "package_manager", manager}
	if err := serverupdates.Configure(c, env, s.Server, manager, enabled, at); err != nil {
		if failed := auditPatching(c, s, "auto_security_updates_updated", true, append(context, "result", "failed", "error", "RuntimeException")...); failed != nil {
			return failed
		}
		return err
	}
	return auditPatching(c, s, "auto_security_updates_updated", false, append(context, "result", "success")...)
}

// patchesAutomatic is ServerSecurityPatchesController::toggleAutomaticSecurityUpdates().
func patchesAutomatic(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("autoSecurityUpdatesTime", "nullable", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	enabled, at := !s.Is("is_auto_security_updates_enabled"), phpvalue.Trim(in.Text("autoSecurityUpdatesTime"))
	if !serverupdates.ValidTime(at) {
		return dialog(c, "error", invalidUpdateTime)
	}
	if err := applySecurityUpdates(c, s, enabled, at); err != nil {
		return dialogError(c, err)
	}
	err = s.Change(c, func(u *apiwrite.Unit, _, settings *apiwrite.Record) error {
		for _, column := range []struct {
			name  string
			value any
		}{{"is_auto_security_updates_enabled", enabled}, {"auto_security_updates_time", at}, {"auto_security_updates_last_run", nil}} {
			if err := settings.Set(column.name, column.value); err != nil {
				return err
			}
		}
		if err := u.Save(settings); err != nil || !enabled {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\ServerAutoSecurityUpdatesCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", s.ID)}})
		return nil
	})
	if err != nil {
		return dialogError(c, err)
	}
	if enabled {
		return dialog(c, "success", "Automatic security updates turned on.")
	}
	return dialog(c, "success", "Automatic security updates turned off.")
}

// patchesLog is ServerSecurityPatchesController::automaticUpdatesLog().
func patchesLog(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		return dialog(c, "error", managedElsewhere)
	}
	manager := jsonColumn(s, "patch_check_result").Get("package_manager")
	if !serverupdates.Automatic(manager) {
		return dialog(c, "error", escape(`The update log is available only on Debian, Ubuntu, and RHEL-family servers. Run "Check for updates" first, so Coolify knows the package manager.`))
	}
	output, err := run(c, s, remote.Opts{}, serverupdates.LogCommand(manager))
	if err != nil {
		return dialogError(c, err)
	}
	if output = phpvalue.Trim(output); output == "" {
		output = "The server returned no log output."
	}
	return c.JSON(http.StatusOK, inertia.P("log", output))
}

// patchesCheck is ServerSecurityPatchesController::check().
func patchesCheck(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", managedElsewhere))
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	if err := env.Cache.PutValue(c, patchCheckMark+s.UUID, true, 15*time.Minute); err != nil {
		return nil, err
	}
	if err := env.Push(c, `App\Jobs\ServerPatchCheckJob`, handoff.Args{"server": handoff.Model("Server", s.ID), "manual": true}); err != nil {
		return nil, err
	}
	patch, err := patchState(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("patch", patch.With("checking", true)))
}

// patchesUpdate is ServerSecurityPatchesController::update(). It updates only packages of the last check.
func patchesUpdate(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("all", "sometimes", "boolean"), apiwrite.F("packages", "sometimes", "array", "max:10000"),
		apiwrite.F("packages.*", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	all := in.Boolean("all", false)
	var asked []string
	switch list := in.Get("packages").(type) {
	case []any:
		for _, name := range list {
			asked = append(asked, apiwrite.String(name))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			asked = append(asked, apiwrite.String(list.Get(key)))
		}
	}
	packages := []string{}
	for _, update := range updatesOf(jsonColumn(s, "patch_check_result"), "updates") {
		if name := apiwrite.String(update.Get("package")); !all && slices.Contains(asked, name) {
			packages = append(packages, name)
		}
	}
	switch {
	case all || len(packages) > 0:
	case len(asked) == 1:
		return dialog(c, "error", "This package has no update in the last check.")
	default:
		return dialog(c, "error", "Select the packages to update.")
	}
	started, err := updatePackages(c, s, all, packages)
	if err != nil {
		return dialogError(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("activityId", started))
}

// updatePackages is StartServerPackageUpdate. It returns the activity.
func updatePackages(c *webauth.Context, s *webservers.Server, all bool, packages []string) (int64, error) {
	result := jsonColumn(s, "patch_check_result")
	manager := result.Get("package_manager")
	if s.IsTransferredAway() {
		return 0, refusal(managedElsewhere)
	}
	if !apiwrite.Bool(manager) || !apiwrite.Bool(result.Get("osId")) {
		return 0, refusal(`Run "Check for updates" first.`)
	}
	if ready, err := respondsNow(c, s); err != nil {
		return 0, err
	} else if !ready {
		return 0, refusal(notReady)
	}
	names := []string{}
	for _, name := range packages {
		if !serverupdates.ValidPackage(name) {
			return 0, refusal("Invalid package name. Package names can only contain alphanumeric characters, hyphens, underscores, periods, plus signs, and colons.")
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if !all && serverupdates.FullUpgradeOnly(manager) {
		return 0, refusal(`This operating system supports only a full system upgrade. Use "Update all packages".`)
	}
	commands := serverupdates.UpgradeCommands(manager, names)
	if commands == nil {
		return 0, refusal("OS not supported")
	}
	audited := any(packages)
	if all {
		audited = "all"
	}
	return startPackages(c, s, commands, manager, names, audited, "")
}

// respondsNow is serverStatus(): it tests the SSH connection. The resources of a server that does not answer become exited.
func respondsNow(c *webauth.Context, s *webservers.Server) (bool, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return false, err
	}
	if problem, err := env.ValidateConnection(c, s.Server); err != nil {
		return false, err
	} else if problem != "" {
		return false, containerstatus.MarkExited(c, env, s.ID)
	}
	return env.Functional(s.Server), nil
}

// startPackages starts the commands of a package action and returns its activity.
func startPackages(c *webauth.Context, s *webservers.Server, commands []string, manager any, names []string, audited any, action string) (started int64, err error) {
	id := databaseops.UUID()
	data := handoff.Args{"update_id": id, "server_uuid": s.UUID, "packages": names, "package_manager": manager,
		"actor_id": c.User.ID, "actor_name": c.User.Name, "actor_email": c.User.Email}
	if action != "" {
		data["action"] = action
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) (err error) {
		started, err = activity.Start(u, s.Server.Server, commands, activity.Options{TypeUUID: id, Event: "ServerPackagesUpdateFinished", EventData: data})
		if err != nil {
			return err
		}
		return u.Audit("ui.server.packages_update_requested", webservers.AuditContext(server, "packages", audited, "package_manager", manager, "activity_id", started))
	})
	return started, err
}

// patchesRemoveUnused is ServerSecurityPatchesController::removeUnused().
func patchesRemoveUnused(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		return dialog(c, "error", managedElsewhere)
	}
	manager := jsonColumn(s, "patch_check_result").Get("package_manager")
	commands := serverupdates.CleanupCommands(manager)
	if commands == nil {
		return dialog(c, "error", "Coolify cannot remove unused packages on this operating system.")
	}
	if ready, err := respondsNow(c, s); err != nil {
		return nil, err
	} else if !ready {
		return dialog(c, "error", notReady)
	}
	started, err := startPackages(c, s, commands, manager, []string{}, "unused", "remove_unused")
	if err != nil {
		return dialogError(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("activityId", started))
}

// patchesReboot is ServerSecurityPatchesController::reboot().
func patchesReboot(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		return dialog(c, "error", managedElsewhere)
	}
	if err := reboot(c, s); err != nil {
		if failed := auditPatching(c, s, "reboot_requested", true, "result", "failed", "error", "RuntimeException"); failed != nil {
			return nil, failed
		}
		return dialogError(c, err)
	}
	if err := auditPatching(c, s, "reboot_requested", false, "result", "started"); err != nil {
		return nil, err
	}
	return dialog(c, "success", "Reboot started. The server is back in a few minutes, and Coolify then checks it again.")
}

// reboot is RebootServer. The check after it clears the state "Reboot required".
func reboot(c *webauth.Context, s *webservers.Server) error {
	env, err := webservers.Environment(c)
	if err != nil {
		return err
	}
	if !env.Functional(s.Server) {
		return refusal(notReady)
	}
	output, err := run(c, s, remote.Opts{}, serverupdates.RebootCommand)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "REBOOT_SCHEDULED") {
		return refusal("The reboot could not be started.")
	}
	return env.Queue.Push(c, handoff.Job{Class: `App\Jobs\ServerPatchCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", s.ID), "manual": true}, Delay: rebootDelay})
}

// patchesTestEmail is ServerSecurityPatchesController::testEmail().
func patchesTestEmail(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	if c.App.Env != "local" {
		return dialog(c, "error", "Test email functionality is only available in development mode.")
	}
	data := jsonColumn(s, "patch_check_result")
	if len(updatesOf(data, "updates")) == 0 {
		example := func(name, current, next, repository string) any {
			return apiwrite.M("package", name, "current_version", current, "new_version", next, "architecture", "amd64", "repository", repository)
		}
		data = apiwrite.M("total_updates", 3, "updates", []any{
			example("docker-ce", "24.0.7-1", "25.0.1-1", "stable"),
			example("openssh-server", "8.9p1-3", "9.0p1-1", "noble-security"),
			example("curl", "7.81.0-1", "7.85.0-1", "noble-updates"),
		}, "osId", "ubuntu", "package_manager", "apt")
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	if err := env.Push(c, handoff.Notifications+`Server\ServerPatchCheck`, handoff.Args{
		"notifiable": handoff.Model("Team", s.TeamID), "server": handoff.Model("Server", s.ID), "patchData": data,
	}); err != nil {
		return nil, err
	}
	return dialog(c, "success", "Test email sent successfully! Check your email inbox.")
}
