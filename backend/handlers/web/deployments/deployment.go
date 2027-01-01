package deployments

import (
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

type partialQuery struct {
	count   int
	countOK bool
	digest  string
}

// parsePartial reads the optional poll parameters. Without partial=1, state answers as before.
func parsePartial(c *webauth.Context) *partialQuery {
	if c.Query("partial") != "1" {
		return nil
	}
	q := &partialQuery{digest: c.Query("lineDigest")}
	if n, err := strconv.Atoi(c.Query("lineCount")); err == nil && n >= 0 {
		q.count, q.countOK = n, true
	}
	return q
}

// state is deploymentState(): the log viewer and its buttons.
func state(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (inertia.Props, error) {
	return stateWithPartial(c, u, app, d, nil)
}

func stateWithPartial(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue, partial *partialQuery) (inertia.Props, error) {
	status := d.Status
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
	if status == deployqueue.Failed && strings.Contains(phpvalue.OrEmpty(d.Logs), hostKeyChangedHint) {
		source = c.Path("project.application.source", app.Parameters()...)
	}
	uuid := d.DeploymentUUID
	url := func(action string) string {
		return c.Path("resource.deployments."+action, "uuid", app.UUID(), "deployment_uuid", uuid)
	}
	props := inertia.P("uuid", uuid, "url", resourcepage.DeploymentURL(c, app, uuid), "status", status, "statusLabel", label, "statusType", kind, "running", !done(d),
		"debugEnabled", log.canUpdate && log.debug, "canUpdate", log.canUpdate, "canDownloadAllLogs", app.Allows("write"), "lines", lines, "hostKeyChangedSourceUrl", source,
		"imageScanGate", gate,
		"urls", inertia.P("debug", url("debug"), "cancel", url("cancel"), "forceStart", url("force-start"), "deployAnyway", url("deploy-anyway"), "export", url("export"), "downloadAll", url("download-all")))
	if partial == nil {
		return props, nil
	}
	all := len(shownLines)
	answer, sent := lines, false
	if partial.countOK && partial.count <= all && matchesLineDigest(shownLines, partial.count, partial.digest) {
		answer, sent = lines[partial.count:], true
	}
	return props.With("lines", answer).With("linesPartial", sent).With("lineCount", all).With("lineDigest", lineDigest(shownLines, all)), nil
}

func deploymentOf(u *apiwrite.Unit, app *resourcepage.Resource, uuid string) (*models.ApplicationDeploymentQueue, error) {
	d, err := models.First[models.ApplicationDeploymentQueue](u.Ctx, "id", "deployment_uuid=$1 AND application_id=$2", uuid, apiwrite.String(app.ID()))
	if err == nil && d == nil {
		return nil, webauth.Missing("ApplicationDeploymentQueue")
	}
	return d, err
}

type deploymentHandler func(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error)

// OfDeployment finds the application and the deployment of an endpoint under resources/deployments/{uuid}.
func OfDeployment(h deploymentHandler) webauth.Handler {
	return resourcepage.InUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
		app, err := resourcepage.ByUUID(c, u, "application", c.Params["uuid"])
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
func withState(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue, toasts ...resources.Toast) (*webauth.Response, error) {
	if err := models.Refresh(u.Ctx, d); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return resourcepage.Answer(c, inertia.P("deployment", now), toasts...)
}

func ShowState(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	now, err := stateWithPartial(c, u, app, d, parsePartial(c))
	if err != nil {
		return nil, err
	}
	return c.JSON(200, now)
}

// toastOf answers an exception that PHP catches with an error toast.
func toastOf(c *webauth.Context, err error) (*webauth.Response, error) {
	if text, ok := resourcepage.Shown(err); ok {
		return resourcepage.Answer(c, nil, resourcepage.Failure(phpvalue.EscapeHTML(text)))
	}
	return nil, err
}

func ToggleDebug(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	if err := app.AuthorizeAll("update"); err != nil {
		return toastOf(c, err)
	}
	settings, err := app.Settings(u)
	if err != nil {
		return nil, err
	}
	if err := resourcepage.SaveSettings(u, app, settings, apiwrite.M("is_debug_enabled", !settings.IsDebugEnabled)); err != nil {
		return nil, err
	}
	now, err := state(c, u, app, d)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("deployment", now))
}

// Cancel is CancelApplicationDeployment. The deployment stays cancelled when the cleanup on the server fails.
func Cancel(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	if err := app.AuthorizeAll("deploy"); err != nil {
		text, ok := resourcepage.Shown(err)
		if !ok {
			return nil, err
		}
		return withState(c, u, app, d, resourcepage.Failure(phpvalue.EscapeHTML(text)))
	}
	current, err := models.Lock[models.ApplicationDeploymentQueue](u.Ctx, d.ID)
	if err != nil {
		return nil, err
	}
	if current == nil || !slices.Contains([]string{deployqueue.Queued, deployqueue.InProgress}, current.Status) {
		return withState(c, u, app, d, resources.Toast{Type: "info", Title: "Info", Text: "This deployment already ended, so it was not cancelled."})
	}
	if err := models.Update(u.Ctx, current, apiwrite.M("status", deployqueue.Cancelled)); err != nil {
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
	application, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	if err := deployqueue.AdvanceAfterCancel(u, application, server); err != nil {
		return nil, err
	}
	if failed == nil {
		return withState(c, u, app, d)
	}
	text, ok := resourcepage.Shown(failed)
	if !ok {
		return nil, webauth.Keep(failed)
	}
	return withState(c, u, app, d, resourcepage.Failure(phpvalue.EscapeHTML(text)))
}

// cancelledOn is the server of the team that the deployment used, or nil.
func cancelledOn(u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*int64, error) {
	id := d.ServerID
	if id == nil {
		server, err := app.Server(u)
		if err != nil || server == nil {
			return nil, err
		}
		id = &server.ID
	}
	owned, err := models.ExistsOwned[models.Server](u.Ctx, app.Team, "id=$2", id)
	if err != nil || !owned {
		return nil, err
	}
	return id, nil
}

func ForceStart(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	if err := app.AuthorizeAll("deploy"); err != nil {
		return toastOf(c, err)
	}
	started, err := deployqueue.Start(u, d.ID, true)
	if err != nil {
		return toastOf(c, err)
	}
	if !started {
		return withState(c, u, app, d, resources.Toast{Type: "info", Title: "Info", Text: "This deployment is no longer queued, so it was not started again."})
	}
	return withState(c, u, app, d)
}

// DeployAnyway is RedeployBlockedDeployment: it deploys the same commit without the image scan gate.
func DeployAnyway(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	if err := app.AuthorizeAll("update"); err != nil {
		return nil, err
	}
	gate, _ := d.ScanGateResult.Decode().(*apiwrite.Map)
	if gate == nil || !apiwrite.Bool(gate.Get("blocked")) {
		return resourcepage.Answer(c, nil, resourcepage.Failure("This deployment was not blocked."))
	}
	newer, err := models.Exists[models.ApplicationDeploymentQueue](u.Ctx, "application_id=$1 AND pull_request_id=$2 AND status<>'skipped' AND id>$3", apiwrite.String(app.ID()), d.PullRequestID, d.ID)
	if err != nil {
		return nil, err
	}
	if newer || d.Status == "skipped" {
		return resourcepage.Answer(c, nil, resourcepage.Failure("A newer deployment exists."))
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	application, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	request := deployqueue.Request{Application: application, UUID: uuid, PullRequest: d.PullRequestID, Commit: d.Commit, GitType: d.GitType,
		OnlyThisServer: d.OnlyThisServer, ImageTag: d.DockerRegistryImageTag, BypassedBy: &c.User.ID}
	if image, ok := gate.Get("repo_digest").(string); ok && application.BuildPack == "dockerimage" {
		request.PinnedImage = image
	}
	if request.Server, err = deploymentServer(u, app, d); err != nil {
		return nil, err
	}
	if request.Server != nil && d.DestinationID != nil {
		if request.Destination, err = webplace.First(u, "standalone_docker", "id", "id=$1 AND server_id=$2", apiwrite.Int(*d.DestinationID), request.Server.ID); err != nil {
			return nil, err
		}
	}
	result, err := deployqueue.Queue(u, request)
	if err != nil {
		return toastOf(c, err)
	}
	if result.Status != deployqueue.StatusQueued {
		return resourcepage.Answer(c, nil, resources.Toast{Type: "error", Title: "Deploy did not start.", Text: phpvalue.EscapeHTML(result.Message)})
	}
	return resourcepage.Answer(c, inertia.P("redirect", resourcepage.DeploymentURL(c, app, uuid)), resourcepage.Success("Deploy started."))
}

func Export(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
	in, err := resourcepage.Validate(c, apiwrite.F("withTimestamps", "boolean"), apiwrite.F("search", "nullable|string|max:1000"))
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

func DownloadAll(c *webauth.Context, u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*webauth.Response, error) {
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

// deploymentServer is Application::deploymentServer(): the server of the deployment, or nil when the application does not run on it anymore.
func deploymentServer(u *apiwrite.Unit, app *resourcepage.Resource, d *models.ApplicationDeploymentQueue) (*models.Server, error) {
	own, err := app.Server(u)
	if err != nil {
		return nil, err
	}
	var id int64
	if d.ServerID != nil {
		id = *d.ServerID
	}
	if own != nil && own.ID == id {
		return own, nil
	}
	return models.First[models.Server](u.Ctx, "id", "id=$1 AND id IN (SELECT server_id FROM additional_destinations WHERE application_id=$2)", id, app.ID())
}
