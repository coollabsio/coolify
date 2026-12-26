package servers

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/jobs/misc"
	"app/internal/phpvalue"
	"app/internal/serversetup"
	"app/internal/webaction"
	"app/internal/webauth"
)

const needsBuildRole = webaction.Refusal("GitHub Actions runners need a server with the Builds only or Deployments and builds role.")

// ownRunners finds a server of the current team that the user can update.
func ownRunners(fn func(*webauth.Context, *Server) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := Find(c, c.Params["server_uuid"])
		if err != nil {
			return nil, err
		}
		if err := s.Authorize(c); err != nil {
			return nil, err
		}
		return fn(c, s)
	}
}

// updatesApp is the update policy of a GitHub App of the team of the server. The user can update the server already.
func updatesApp(c *webauth.Context, systemWide bool) error {
	if systemWide && !c.User.InstanceAdmin() {
		return webauth.Forbidden
	}
	return nil
}

// runnerToasts are the toasts for the warnings, then the one of the success.
func runnerToasts(warnings []string, success string) []any {
	out := []any{}
	for _, warning := range warnings {
		out = append(out, apiwrite.M("type", "warning", "title", "Warning", "description", serversetup.EscapeHTML(warning)))
	}
	return append(out, apiwrite.M("type", "success", "title", "Success", "description", serversetup.EscapeHTML(success)))
}

// RunnersSave is ServerGithubRunnersController::save().
var RunnersSave = ownRunners(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	in := pick(c, runnerDefaults().Keys())
	again := func(form, errors inertia.Props) (*webauth.Response, error) {
		RenderAs(c, s, "server.github-runners")
		return runnersPage(c, form, errors)
	}
	warnings, err := s.saveRunners(c, in)
	var invalid webaction.InvalidForm
	switch {
	case err == nil:
		c.Flash("toasts", runnerToasts(warnings, "GitHub runner settings saved."))
		return again(nil, nil)
	case errors.Is(err, webauth.Forbidden):
		return nil, err
	case errors.As(err, &invalid):
		return again(props(in), webaction.FirstMessages(invalid.Errors))
	case !flashFailure(c, err):
		return nil, err
	}
	return again(props(in), nil)
})

// RunnersToggle is ServerGithubRunnersController::toggle(). The first use saves the standard settings.
var RunnersToggle = ownRunners(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	config, err := s.runnerConfig(c)
	if err != nil {
		return nil, err
	}
	var warnings []string
	message := "GitHub runner settings saved."
	switch {
	case config == nil:
		apps, failure := s.runnerApps(c)
		if failure != nil {
			return nil, failure
		}
		warnings, err = s.saveRunners(c, apiwrite.Input{Map: runnerValues(nil, apps)})
	case apiwrite.Bool(config.Get("is_enabled")):
		message = "GitHub runners disabled. Running jobs continue until they finish."
		err = s.disableRunners(c)
	default:
		message = "GitHub runners enabled."
		warnings, err = s.enableRunners(c, apiwrite.Int(config.Get("github_app_id")))
	}
	list := runnerToasts(warnings, message)
	if err != nil {
		shown, err := errorToast(err)
		if err != nil {
			return nil, err
		}
		list = []any{apiwrite.M("type", shown.kind, "title", "Error", "description", shown.html)}
	}
	return c.JSON(http.StatusOK, inertia.P("toasts", list))
})

func finishRunner(u *apiwrite.Unit, id int64, message string) error {
	runner, err := u.Load("github_runner_execution", "id=$1", id)
	if err != nil || runner == nil {
		return err
	}
	if err := runner.Fill(apiwrite.M("status", "cancelled", "error_message", message, "completed_at", cmp.Or(runner.Raw("completed_at"), any(u.Now())))); err != nil {
		return err
	}
	return u.Save(runner)
}

func cleanRunner(u *apiwrite.Unit, id int64) {
	u.Dispatch(handoff.Job{Class: `App\Jobs\CleanupGithubRunnerJob`, Args: handoff.Args{"executionId": id}})
}

func runnerIDs(u *apiwrite.Unit, where string, id int64) (ids []int64, err error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT id FROM github_runner_executions WHERE `+where, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// changeRunners sets is_enabled and audits it. It gives the changed record.
func (s *Server) changeRunners(u *apiwrite.Unit, server *apiwrite.Record, enabled bool) (*apiwrite.Record, error) {
	config, err := loadRunnerConfig(u, s.ID)
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, webauth.Missing("GithubRunnerConfig")
	}
	if err := config.Fill(apiwrite.M("is_enabled", enabled)); err != nil {
		return nil, err
	}
	if err := u.Save(config); err != nil {
		return nil, err
	}
	return config, u.Audit("ui.server.github_runners."+map[bool]string{true: "enabled", false: "disabled"}[enabled], AuditContext(server))
}

// disableRunners removes the idle runners too, so that GitHub cannot give them new jobs.
func (s *Server) disableRunners(c *webauth.Context) error {
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		config, err := s.changeRunners(u, server, false)
		if err != nil {
			return err
		}
		idle, err := runnerIDs(u, "github_runner_config_id=$1 AND status='idle' ORDER BY id", config.ID())
		if err != nil {
			return err
		}
		for _, id := range idle {
			if err := finishRunner(u, id, "Runners were disabled on this server."); err != nil {
				return err
			}
			cleanRunner(u, id)
		}
		return nil
	})
}

func (s *Server) enableRunners(c *webauth.Context, app int64) ([]string, error) {
	if !s.canBuild() {
		return nil, needsBuildRole
	}
	var a runnerApp
	var runners, actions, events string
	if err := c.App.DB.QueryRowContext(c, `SELECT id,COALESCE(organization,''),COALESCE(organization_self_hosted_runners,''),COALESCE(actions,''),COALESCE(webhook_events::text,''),is_system_wide
 FROM github_apps WHERE id=$1`, app).Scan(&a.id, &a.organization, &runners, &actions, &events, &a.systemWide); err != nil {
		return nil, err
	}
	if err := updatesApp(c, a.systemWide); err != nil {
		return nil, err
	}
	a.missing = missingForRunners(a.organization, runners, actions, []byte(events))
	warnings, err := prepareRunnerGroup(c, a)
	if err != nil {
		return nil, err
	}
	return warnings, s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if _, err := s.changeRunners(u, server, true); err != nil {
			return err
		}
		waiting, err := runnerIDs(u, "github_app_id=$1 AND status='queued' ORDER BY id LIMIT 10", app)
		for _, id := range waiting {
			u.Dispatch(handoff.Job{Class: `App\Jobs\ProvisionGithubRunnerJob`, Args: handoff.Args{"executionId": id}})
		}
		return err
	})
}

// prepareRunnerGroup is SaveGithubRunnerConfig::prepareRunnerGroup().
func prepareRunnerGroup(c *webauth.Context, app runnerApp) ([]string, error) {
	if len(app.missing) > 0 {
		return []string{"The GitHub App is not ready for runners. Coolify cannot take workflow jobs until you update its permissions on GitHub."}, nil
	}
	standard, err := misc.EnsureRunnerGroup(c, dependencies(c), app.id)
	if err != nil || !standard {
		return nil, err
	}
	return []string{"Runners use the Default runner group of the organization. Check which repositories can use that group on GitHub."}, nil
}

var (
	runnerLabel    = regexp.MustCompile(`\A[a-z0-9][a-z0-9._-]{0,99}\z`)
	generalLabels  = []string{"self-hosted", "linux", "x64", "arm64", "arm", "windows", "macos"}
	runnerNumbers  = []string{"maxRunners", "capacityWaitTimeout", "idleTimeout", "jobTimeout"}
	runnerSwitches = []string{"isDedicated", "allowPullRequests"}
)

func invalidField(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return webaction.InvalidForm{Errors: errs}
}

// runnerLabels is SaveGithubRunnerConfig::parseLabels().
func runnerLabels(text string) ([]any, error) {
	var labels []string
	for label := range strings.SplitSeq(text, ",") {
		label = strings.ToLower(phpvalue.Trim(label))
		if label != "" && label != "0" && !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
	}
	for _, label := range labels {
		if !runnerLabel.MatchString(label) {
			return nil, invalidField("labels", fmt.Sprintf(`The label "%s" can only contain letters, numbers, dots, dashes, and underscores.`, label))
		}
	}
	var custom []any
	for _, label := range labels {
		if !slices.Contains(generalLabels, label) {
			custom = append(custom, label)
		}
	}
	if len(custom) == 0 {
		return nil, invalidField("labels", `Add at least one custom label, for example "coolify". Coolify only takes jobs that ask for a custom label.`)
	}
	return custom, nil
}

// saveRunners is saveConfig(). It gives the warnings.
func (s *Server) saveRunners(c *webauth.Context, in apiwrite.Input) ([]string, error) {
	apps, err := s.runnerApps(c)
	if err != nil {
		return nil, err
	}
	allowed := make([]string, len(apps))
	for i, a := range apps {
		allowed[i] = apiwrite.String(a.id)
	}
	const minutes = "max:1440"
	if err := webaction.Validate(in, nil,
		apiwrite.F("githubAppId", "required", "integer", "in:"+strings.Join(allowed, ",")),
		apiwrite.F("labels", "required", "string", "max:1000"),
		apiwrite.F("maxRunners", "required", "integer", "min:1", "max:32"),
		apiwrite.F("dockerMode", "required", "in:dind,sysbox,none"),
		apiwrite.F("runnerImage", "nullable", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat)),
		apiwrite.F("cpuLimit", "nullable", "string", `regex:/\A\d+(\.\d+)?\z/`),
		apiwrite.F("memoryLimit", "nullable", "string", `regex:/\A\d+[bkmg]?\z/i`),
		apiwrite.F("capacityWaitTimeout", "required", "integer", "min:1", minutes),
		apiwrite.F("idleTimeout", "required", "integer", "min:1", minutes),
		apiwrite.F("jobTimeout", "required", "integer", "min:1", "max:7200"),
		apiwrite.F("isDedicated", "required", "boolean"),
		apiwrite.F("allowPullRequests", "required", "boolean")); err != nil {
		return nil, err
	}
	labels, err := runnerLabels(in.Text("labels"))
	if err != nil {
		return nil, err
	}
	app := apps[slices.Index(allowed, apiwrite.String(apiwrite.Int(in.Get("githubAppId"))))]
	if err := updatesApp(c, app.systemWide); err != nil {
		return nil, err
	}
	if in.Text("dockerMode") == "sysbox" {
		installed, err := s.hasSysbox(c)
		if err != nil {
			return nil, err
		}
		if !installed {
			return nil, invalidField("dockerMode", "Sysbox is not installed on this server. Install it, then save again.")
		}
	}
	if !s.canBuild() {
		return nil, needsBuildRole
	}
	config, err := s.runnerConfig(c)
	if err != nil {
		return nil, err
	}
	var warnings []string
	if config == nil || apiwrite.Bool(config.Get("is_enabled")) {
		if warnings, err = prepareRunnerGroup(c, app); err != nil {
			return nil, err
		}
	}
	text := func(field string) any {
		if value := phpvalue.Trim(in.Text(field)); value != "" {
			return value
		}
		return nil
	}
	values := apiwrite.M("github_app_id", app.id, "labels", labels, "max_runners", nil, "docker_mode", in.Text("dockerMode"), "runner_image", text("runnerImage"),
		"cpu_limit", text("cpuLimit"), "memory_limit", text("memoryLimit"))
	if limit, ok := text("memoryLimit").(string); ok {
		values.Set("memory_limit", strings.ToLower(limit))
	}
	for _, field := range runnerNumbers {
		values.Set(runnerColumns[field], apiwrite.Int(in.Get(field)))
	}
	for _, field := range runnerSwitches {
		values.Set(runnerColumns[field], apiwrite.Bool(in.Get(field)))
	}
	return warnings, s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		return saveRunnerConfig(u, server, app, values)
	})
}

func saveRunnerConfig(u *apiwrite.Unit, server *apiwrite.Record, app runnerApp, values *apiwrite.Map) error {
	config, err := loadRunnerConfig(u, server.ID())
	if err != nil {
		return err
	}
	event, changed := "updated", []string(nil)
	if config == nil {
		event, changed = "created", values.Keys()
		created := apiwrite.M("server_id", server.ID())
		for _, column := range values.Keys() {
			created.Set(column, values.Get(column))
		}
		if _, err := u.Create("github_runner_config", created); err != nil {
			return err
		}
	} else {
		if err := config.Fill(values); err != nil {
			return err
		}
		if changed = config.ChangedFields(); len(changed) == 0 {
			return nil
		}
		if err := u.Save(config); err != nil {
			return err
		}
	}
	return u.Audit("ui.server.github_runners."+event, AuditContext(server, "github_app_uuid", app.uuid, "github_app_name", app.name, "changed_fields", changed))
}

// RunnersCancel is ServerGithubRunnersController::cancel().
var RunnersCancel = ownRunners(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("execution", "required", "integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	id := apiwrite.Int(in.Get("execution"))
	var shown any
	err := c.Write(func(u *apiwrite.Unit) error {
		var status string
		var onServer bool
		err := u.Tx.QueryRowContext(u.Ctx, `SELECT e.status,e.server_id IS NOT NULL FROM github_runner_executions e WHERE `+runnersOf+` AND e.id=$2`, s.ID, id).Scan(&status, &onServer)
		if webaction.IsMissing(err) {
			return webauth.NotFound
		}
		if err != nil || !slices.Contains(activeRunner, status) {
			return err
		}
		if onServer {
			cleanRunner(u, id)
		}
		shown = inertia.P("type", "success", "title", "Success", "description", "Runner cancelled.")
		return finishRunner(u, id, "Cancelled by a user.")
	})
	if err != nil {
		return nil, err
	}
	history, err := s.runnerHistory(c, in.Map)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", shown, "executions", history))
})
