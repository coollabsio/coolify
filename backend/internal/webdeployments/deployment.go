package webdeployments

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

// state is deploymentState(): the log viewer and its buttons.
func state(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (inertia.Props, error) {
	status := d.Text("status")
	label, kind := statusView(status)
	gate, blocked, err := scanGate(d)
	if err != nil {
		return nil, err
	}
	if blocked {
		label, kind = "Blocked", "error"
	}
	log, err := reader(u, app, d)
	if err != nil {
		return nil, err
	}
	shownLines, err := log.lines()
	if err != nil {
		return nil, err
	}
	lines := []inertia.Props{}
	for _, line := range shownLines {
		lines = append(lines, inertia.P("timestamp", line.time, "text", line.String(), "command", line.command, "hidden", line.hidden, "stderr", line.stderr))
	}
	var source any
	if status == deployqueue.Failed && strings.Contains(d.Text("logs"), hostKeyChangedHint) {
		source = c.Path("project.application.source", app.Parameters()...)
	}
	uuid := d.Text("deployment_uuid")
	url := func(action string) string {
		return c.Path("resource.deployments."+action, "uuid", app.UUID(), "deployment_uuid", uuid)
	}
	return inertia.P("uuid", uuid, "url", deploymentURL(c, app, uuid), "status", status, "statusLabel", label, "statusType", kind, "running", !done(d),
		"debugEnabled", log.canUpdate && log.debug, "canUpdate", log.canUpdate, "canDownloadAllLogs", app.Allows("write"), "lines", lines, "hostKeyChangedSourceUrl", source,
		"imageScanGate", gate,
		"urls", inertia.P("debug", url("debug"), "cancel", url("cancel"), "forceStart", url("force-start"), "deployAnyway", url("deploy-anyway"), "export", url("export"), "downloadAll", url("download-all"))), nil
}

func deploymentOf(u *apiwrite.Unit, app *resource, uuid string) (*apiwrite.Record, error) {
	d, err := webplace.First(u, deploymentKind, "id", "deployment_uuid=$1 AND application_id=$2", uuid, apiwrite.String(app.ID()))
	if err == nil && d == nil {
		return nil, webauth.Missing("ApplicationDeploymentQueue")
	}
	return d, err
}

type deploymentHandler func(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error)

// ofDeployment finds the application and the deployment of an endpoint under resources/deployments/{uuid}.
func ofDeployment(h deploymentHandler) webauth.Handler {
	run := inUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
		app, err := byUUID(c, u, "application", c.Params["uuid"])
		if err != nil {
			return nil, err
		}
		d, err := deploymentOf(u, app, c.Params["deployment_uuid"])
		if err != nil {
			return nil, err
		}
		return h(c, u, app, d)
	})
	return func(c *webauth.Context) (*webauth.Response, error) { return unported(run(c)) }
}

// withState answers the toasts and the new state of the deployment.
func withState(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record, toasts ...toast) (*webauth.Response, error) {
	if err := u.Refresh(d); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return answer(c, inertia.P("deployment", now), toasts...)
}

// readable checks that Go can show the state after the write. Call it before the write.
func readable(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) error {
	_, err := state(c, u, app, d)
	return err
}

func showState(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, now)
}

// toastOf answers an exception that PHP catches with an error toast.
func toastOf(c *webauth.Context, err error) (*webauth.Response, error) {
	if text, ok := shown(err); ok {
		return answer(c, nil, failure(e(text)))
	}
	return nil, err
}

func toggleDebug(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.authorize("update"); err != nil {
		return toastOf(c, err)
	}
	if err := readable(c, u, app, d); err != nil {
		return nil, err
	}
	settings, err := app.settings(u)
	if err != nil {
		return nil, err
	}
	if err := settings.Set("is_debug_enabled", !apiwrite.Bool(settings.Get("is_debug_enabled"))); err != nil {
		return nil, err
	}
	if err := saveSettings(u, app, settings); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("deployment", now))
}

// saveSettings is saveApplicationSettingsWithAudit().
func saveSettings(u *apiwrite.Unit, app *resource, settings *apiwrite.Record) error {
	changed := []any{}
	for _, field := range settings.Dirty() {
		if !apiwrite.LooseEqual(settings.Original(field), settings.Get(field)) {
			changed = append(changed, field)
		}
	}
	if err := u.Save(settings); err != nil || len(changed) == 0 {
		return err
	}
	return u.Audit("ui.application.settings_updated", apiwrite.M("team_id", app.Team, "application_uuid", app.UUID(), "application_name", app.Get("name"), "changed_fields", changed))
}

// cancel is CancelApplicationDeployment. The deployment stays cancelled when the cleanup on the server fails.
func cancel(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := readable(c, u, app, d); err != nil {
		return nil, err
	}
	if err := app.authorize("deploy"); err != nil {
		text, ok := shown(err)
		if !ok {
			return nil, err
		}
		return withState(c, u, app, d, failure(e(text)))
	}
	current, err := u.Load(deploymentKind, "id=$1", d.ID()) // Locks the row.
	if err != nil {
		return nil, err
	}
	if current == nil || !slices.Contains([]string{deployqueue.Queued, deployqueue.InProgress}, current.Text("status")) {
		return withState(c, u, app, d, toast{Type: "info", Title: "Info", Text: "This deployment already ended, so it was not cancelled."})
	}
	if err := current.Set("status", deployqueue.Cancelled); err != nil {
		return nil, err
	}
	if err := u.Save(current); err != nil {
		return nil, err
	}
	server, err := cancelledOn(u, app, current)
	if err != nil {
		return nil, err
	}
	// Its container must go also when the browser disconnects.
	if err := u.Detach(); err != nil {
		return nil, err
	}
	failed := deployqueue.LogOf(current).Add(u, deployqueue.Entry{Text: "Deployment cancelled by user.", Error: true})
	if failed == nil {
		failed = deployqueue.CleanUpCancelled(u, current, app.Team)
	}
	if failed != nil {
		if err := u.Restart(); err != nil {
			return nil, err
		}
	}
	if err := deployqueue.AdvanceAfterCancel(u, app.Record, server); err != nil {
		return nil, err
	}
	if failed == nil {
		return withState(c, u, app, d)
	}
	text, ok := shown(failed)
	if !ok {
		return nil, webauth.Keep(failed)
	}
	return withState(c, u, app, d, failure(e(text)))
}

// cancelledOn is the server of the team that the deployment used, or nil.
func cancelledOn(u *apiwrite.Unit, app *resource, d *apiwrite.Record) (any, error) {
	id := d.Raw("server_id")
	if id == nil {
		server, err := app.server(u)
		if err != nil || server == nil {
			return nil, err
		}
		id = server.ID()
	}
	owned, err := u.Exists("servers WHERE id=$1 AND team_id=$2 AND deleted_at IS NULL", id, app.Team)
	if err != nil || !owned {
		return nil, err
	}
	return id, nil
}

func forceStart(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.authorize("deploy"); err != nil {
		return toastOf(c, err)
	}
	if err := readable(c, u, app, d); err != nil {
		return nil, err
	}
	started, err := deployqueue.Start(u, d.ID(), true)
	if err != nil {
		return toastOf(c, err)
	}
	if !started {
		return withState(c, u, app, d, toast{Type: "info", Title: "Info", Text: "This deployment is no longer queued, so it was not started again."})
	}
	return withState(c, u, app, d)
}

// deployAnyway is RedeployBlockedDeployment: it deploys the same commit without the image scan gate.
func deployAnyway(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.authorize("update"); err != nil {
		return nil, err
	}
	gate, _ := d.Get("scan_gate_result").(*apiwrite.Map)
	if gate == nil || !apiwrite.Bool(gate.Get("blocked")) {
		return answer(c, nil, failure("This deployment was not blocked."))
	}
	newer, err := u.Exists("application_deployment_queues WHERE application_id=$1 AND pull_request_id=$2 AND status<>'skipped' AND id>$3", apiwrite.String(app.ID()), d.Raw("pull_request_id"), d.ID())
	if err != nil {
		return nil, err
	}
	if newer || d.Text("status") == "skipped" {
		return answer(c, nil, failure("A newer deployment exists."))
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	request := deployqueue.Request{Application: app.Record, UUID: uuid, PullRequest: apiwrite.Int(d.Raw("pull_request_id")), Commit: d.Text("commit"), GitType: d.Get("git_type"),
		OnlyThisServer: apiwrite.Bool(d.Get("only_this_server")), ImageTag: d.Get("docker_registry_image_tag"), BypassedBy: c.User.ID}
	if image, ok := gate.Get("repo_digest").(string); ok && app.Text("build_pack") == "dockerimage" {
		request.PinnedImage = image
	}
	if request.Server, err = deploymentServer(u, app, d); err != nil {
		return nil, err
	}
	if request.Server != nil && d.Raw("destination_id") != nil {
		if request.Destination, err = webplace.First(u, "standalone_docker", "id", "id=$1 AND server_id=$2", apiwrite.Int(d.Raw("destination_id")), request.Server.ID()); err != nil {
			return nil, err
		}
		if request.Destination == nil {
			return nil, webresource.Unported("the network of the deployment is on another server")
		}
	}
	result, err := deployqueue.Queue(u, request)
	if err != nil {
		return toastOf(c, err)
	}
	if result.Status != deployqueue.StatusQueued {
		return answer(c, nil, toast{Type: "error", Title: "Deploy did not start.", Text: e(result.Message)})
	}
	return answer(c, inertia.P("redirect", deploymentURL(c, app, uuid)), success("Deploy started."))
}

func export(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	in, err := validate(c, apiwrite.F("withTimestamps", "boolean"), apiwrite.F("search", "nullable|string|max:1000"))
	if err != nil {
		return nil, err
	}
	log, err := reader(u, app, d)
	if err != nil {
		return nil, err
	}
	timestamps := in.Get("withTimestamps") == nil || apiwrite.Bool(in.Get("withTimestamps"))
	text, err := log.export(timestamps, in.Text("search"))
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("logs", text))
}

func downloadAll(c *webauth.Context, u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*webauth.Response, error) {
	if !app.Allows("write") {
		return nil, &webauth.Abort{Status: 403}
	}
	log, err := reader(u, app, d)
	if err != nil {
		return nil, err
	}
	text, err := log.all()
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("logs", text))
}

// Actions are the endpoints of the deployment pages, by route name.
func Actions() map[string]webauth.Handler {
	return map[string]webauth.Handler{
		"resource.deployments.history":       inUnit(history),
		"resource.deployments.state":         ofDeployment(showState),
		"resource.deployments.debug":         ofDeployment(toggleDebug),
		"resource.deployments.cancel":        ofDeployment(cancel),
		"resource.deployments.force-start":   ofDeployment(forceStart),
		"resource.deployments.deploy-anyway": ofDeployment(deployAnyway),
		"resource.deployments.export":        ofDeployment(export),
		"resource.deployments.download-all":  ofDeployment(downloadAll),
	}
}

// deploymentServer is Application::deploymentServer(): the server of the deployment, or nil when the application does not run on it anymore.
func deploymentServer(u *apiwrite.Unit, app *resource, d *apiwrite.Record) (*apiwrite.Record, error) {
	own, err := app.server(u)
	if err != nil {
		return nil, err
	}
	id := apiwrite.Int(d.Raw("server_id"))
	if own != nil && own.ID() == id {
		return own, nil
	}
	return webplace.First(u, "server", "id", "id=$1 AND id IN (SELECT server_id FROM additional_destinations WHERE application_id=$2)", id, app.ID())
}
