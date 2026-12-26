package deployments

import (
	"slices"
	"strings"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
)

// state is deploymentState(): the log viewer and its buttons.
func state(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (inertia.Props, error) {
	status := d.Text("status")
	label, kind := statusView(status)
	gate, blocked, err := scanGate(u, app, d)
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
	return inertia.P("uuid", uuid, "url", support.DeploymentURL(c, app, uuid), "status", status, "statusLabel", label, "statusType", kind, "running", !done(d),
		"debugEnabled", log.canUpdate && log.debug, "canUpdate", log.canUpdate, "canDownloadAllLogs", app.Allows("write"), "lines", lines, "hostKeyChangedSourceUrl", source,
		"imageScanGate", gate,
		"urls", inertia.P("debug", url("debug"), "cancel", url("cancel"), "forceStart", url("force-start"), "deployAnyway", url("deploy-anyway"), "export", url("export"), "downloadAll", url("download-all"))), nil
}

func deploymentOf(u *apiwrite.Unit, app *support.Resource, uuid string) (*apiwrite.Record, error) {
	d, err := webplace.First(u, deploymentKind, "id", "deployment_uuid=$1 AND application_id=$2", uuid, apiwrite.String(app.ID()))
	if err == nil && d == nil {
		return nil, webauth.Missing("ApplicationDeploymentQueue")
	}
	return d, err
}

type deploymentHandler func(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error)

// OfDeployment finds the application and the deployment of an endpoint under resources/deployments/{uuid}.
func OfDeployment(h deploymentHandler) webauth.Handler {
	return support.InUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
		app, err := support.ByUUID(c, u, "application", c.Params["uuid"])
		if err != nil {
			return nil, err
		}
		d, err := deploymentOf(u, app, c.Params["deployment_uuid"])
		if err != nil {
			return nil, err
		}
		return h(c, u, app, d)
	})
}

// withState answers the toasts and the new state of the deployment.
func withState(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record, toasts ...support.Toast) (*webauth.Response, error) {
	if err := u.Refresh(d); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return support.Answer(c, inertia.P("deployment", now), toasts...)
}

func ShowState(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, now)
}

// toastOf answers an exception that PHP catches with an error toast.
func toastOf(c *webauth.Context, err error) (*webauth.Response, error) {
	if text, ok := support.Shown(err); ok {
		return support.Answer(c, nil, support.Failure(support.E(text)))
	}
	return nil, err
}

func ToggleDebug(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.AuthorizeAll("update"); err != nil {
		return toastOf(c, err)
	}
	settings, err := app.Settings(u)
	if err != nil {
		return nil, err
	}
	if err := settings.Set("is_debug_enabled", !apiwrite.Bool(settings.Get("is_debug_enabled"))); err != nil {
		return nil, err
	}
	if err := support.SaveSettings(u, app, settings); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("deployment", now))
}

// Cancel is CancelApplicationDeployment. The deployment stays cancelled when the cleanup on the server fails.
func Cancel(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.AuthorizeAll("deploy"); err != nil {
		text, ok := support.Shown(err)
		if !ok {
			return nil, err
		}
		return withState(c, u, app, d, support.Failure(support.E(text)))
	}
	current, err := u.Load(deploymentKind, "id=$1", d.ID()) // Locks the row.
	if err != nil {
		return nil, err
	}
	if current == nil || !slices.Contains([]string{deployqueue.Queued, deployqueue.InProgress}, current.Text("status")) {
		return withState(c, u, app, d, support.Toast{Type: "info", Title: "Info", Text: "This deployment already ended, so it was not cancelled."})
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
	text, ok := support.Shown(failed)
	if !ok {
		return nil, webauth.Keep(failed)
	}
	return withState(c, u, app, d, support.Failure(support.E(text)))
}

// cancelledOn is the server of the team that the deployment used, or nil.
func cancelledOn(u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (any, error) {
	id := d.Raw("server_id")
	if id == nil {
		server, err := app.Server(u)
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

func ForceStart(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.AuthorizeAll("deploy"); err != nil {
		return toastOf(c, err)
	}
	started, err := deployqueue.Start(u, d.ID(), true)
	if err != nil {
		return toastOf(c, err)
	}
	if !started {
		return withState(c, u, app, d, support.Toast{Type: "info", Title: "Info", Text: "This deployment is no longer queued, so it was not started again."})
	}
	return withState(c, u, app, d)
}

// DeployAnyway is RedeployBlockedDeployment: it deploys the same commit without the image scan gate.
func DeployAnyway(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	if err := app.AuthorizeAll("update"); err != nil {
		return nil, err
	}
	gate, _ := d.Get("scan_gate_result").(*apiwrite.Map)
	if gate == nil || !apiwrite.Bool(gate.Get("blocked")) {
		return support.Answer(c, nil, support.Failure("This deployment was not blocked."))
	}
	newer, err := u.Exists("application_deployment_queues WHERE application_id=$1 AND pull_request_id=$2 AND status<>'skipped' AND id>$3", apiwrite.String(app.ID()), d.Raw("pull_request_id"), d.ID())
	if err != nil {
		return nil, err
	}
	if newer || d.Text("status") == "skipped" {
		return support.Answer(c, nil, support.Failure("A newer deployment exists."))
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
	}
	result, err := deployqueue.Queue(u, request)
	if err != nil {
		return toastOf(c, err)
	}
	if result.Status != deployqueue.StatusQueued {
		return support.Answer(c, nil, support.Toast{Type: "error", Title: "Deploy did not start.", Text: support.E(result.Message)})
	}
	return support.Answer(c, inertia.P("redirect", support.DeploymentURL(c, app, uuid)), support.Success("Deploy started."))
}

func Export(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
	in, err := support.Validate(c, apiwrite.F("withTimestamps", "boolean"), apiwrite.F("search", "nullable|string|max:1000"))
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

func DownloadAll(c *webauth.Context, u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*webauth.Response, error) {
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
		"resource.deployments.history":       support.InUnit(History),
		"resource.deployments.state":         OfDeployment(ShowState),
		"resource.deployments.debug":         OfDeployment(ToggleDebug),
		"resource.deployments.cancel":        OfDeployment(Cancel),
		"resource.deployments.force-start":   OfDeployment(ForceStart),
		"resource.deployments.deploy-anyway": OfDeployment(DeployAnyway),
		"resource.deployments.export":        OfDeployment(Export),
		"resource.deployments.download-all":  OfDeployment(DownloadAll),
	}
}

// deploymentServer is Application::deploymentServer(): the server of the deployment, or nil when the application does not run on it anymore.
func deploymentServer(u *apiwrite.Unit, app *support.Resource, d *apiwrite.Record) (*apiwrite.Record, error) {
	own, err := app.Server(u)
	if err != nil {
		return nil, err
	}
	id := apiwrite.Int(d.Raw("server_id"))
	if own != nil && own.ID() == id {
		return own, nil
	}
	return webplace.First(u, "server", "id", "id=$1 AND id IN (SELECT server_id FROM additional_destinations WHERE application_id=$2)", id, app.ID())
}
