package resources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/cloneresource"
	"app/internal/dbstart"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/lifecycle"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/services"
	"app/internal/stopping"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

// The endpoints of components/resource/ResourceLayout.svelte: ResourceLayoutController.
var (
	LayoutStatus = layoutEndpoint(func(p *Page) (*webauth.Response, error) {
		live, err := Live(p)
		if err != nil {
			return nil, err
		}
		return p.JSON(http.StatusOK, live)
	})
	CheckLayout  = layoutEndpoint(checkContainers)
	ToggleStar   = layoutEndpoint(toggleStar)
	LayoutAction = openLayout(headingAction)
)

// openLayout opens the resource in any team of the user, because the page can stay open after a team switch.
func openLayout(fn func(*Page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return write(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := OpenUUID(c, u, c.Params["type"], c.Params["uuid"])
			if err != nil {
				return nil, err
			}
			return fn(p)
		})
	}
}

func layoutEndpoint(fn func(*Page) (*webauth.Response, error)) webauth.Handler {
	return openLayout(func(p *Page) (*webauth.Response, error) {
		if err := p.Authorize("view"); err != nil {
			return nil, err
		}
		return fn(p)
	})
}

func checkContainers(p *Page) (*webauth.Response, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	toasts := []Toast{}
	if host != nil && host.Functional {
		p.Unit.Dispatch(handoff.Job{Class: `App\Actions\Docker\GetContainersStatus`, Args: handoff.Args{"server": handoff.Model("Server", host.ID)}})
	} else {
		toasts = append(toasts, Toast{"error", "Error", "Server is not functional."})
	}
	live, err := Live(p)
	if err != nil {
		return nil, err
	}
	data := inertia.P("live", live)
	if p.Type == "service" {
		statuses, err := p.partStatuses()
		if err != nil {
			return nil, err
		}
		data = append(data, inertia.Prop{Name: "resourceStatuses", Value: statuses})
	}
	return Toasts(p.Context, data, toasts...)
}

// partStatuses is the JSON text of the status of each container of a service.
func (p *Page) partStatuses() (string, error) {
	statuses := apiwrite.M()
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := p.Unit.List(kind, "ctid", "service_id=$1", p.Record.ID())
		if err != nil {
			return "", err
		}
		for _, part := range parts {
			statuses.Set(part.UUID(), part.Raw("status"))
		}
	}
	if len(statuses.Keys()) == 0 {
		return "[]", nil
	}
	text, err := apiwrite.Encode(statuses)
	return string(text), err
}

func toggleStar(p *Page) (*webauth.Response, error) {
	starred, err := SwitchStar(p.Unit, p.User.ID, p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("starred", starred))
}

// SwitchStar sets or removes the star of the user on a record. class is the PHP class of its model.
func SwitchStar(u *apiwrite.Unit, user int64, class string, id int64) (starred bool, err error) {
	count, err := models.DeleteWhere[models.Star](u.Ctx, ownStar, user, class, id)
	if err == nil && count == 0 {
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO stars(user_id,starrable_type,starrable_id,position,created_at,updated_at)
 SELECT $1,$2,$3,COALESCE(MAX(position),-1)+1,$4,$4 FROM stars WHERE user_id=$1 ON CONFLICT DO NOTHING`,
			user, class, id, u.Now().UTC().Format(time.DateTime))
	}
	return count == 0, err
}

// Starred tells whether the user has a star on a record.
func Starred(u *apiwrite.Unit, user int64, class string, id int64) (bool, error) {
	return models.Exists[models.Star](u.Ctx, ownStar, user, class, id)
}

// outcome is the answer of one heading action: the toasts and the other fields.
type outcome struct {
	toasts []Toast
	data   inertia.Props
}

func say(kind, title, text string) (outcome, error) {
	return outcome{toasts: []Toast{{kind, title, text}}}, nil
}

func answer(pairs ...any) (outcome, error) { return outcome{data: inertia.P(pairs...)}, nil }

var headingActions = map[string]func(*Page) (outcome, error){
	"application.deploy":                     func(p *Page) (outcome, error) { return deploy(p, p.Form().Boolean("force_rebuild", false)) },
	"application.force-deploy-without-cache": func(p *Page) (outcome, error) { return deploy(p, true) },
	"application.restart":                    restartApplication,
	"application.stop":                       stopApplication,
	"application.restart-plan":               restartPlan,
	"application.load-compose":               loadCompose,
	"database.start":                         func(p *Page) (outcome, error) { return startDatabase(p, dbstart.Deps.StartNow, "started") },
	"database.restart": func(p *Page) (outcome, error) {
		return startDatabase(p, dbstart.Deps.RestartNow, "restarted", Toast{"info", "Info", "Restarting database."})
	},
	"database.stop":            stopDatabase,
	"database.reopen":          reopen,
	"service.start":            startService,
	"service.force-deploy":     forceDeployService,
	"service.restart":          func(p *Page) (outcome, error) { return restartService(p, false) },
	"service.pull-and-restart": func(p *Page) (outcome, error) { return restartService(p, true) },
	"service.stop":             stopService,
	"service.reopen":           reopen,
}

func headingAction(p *Page) (*webauth.Response, error) {
	run := headingActions[p.Type+"."+p.Params["action"]]
	if run == nil {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	result, err := run(p)
	if abort, ok := errors.AsType[*webauth.Abort](err); ok {
		return nil, abort
	}
	if text, ok := caught(err); ok {
		result, err = say("error", "Error", phpvalue.EscapeHTML(text))
	}
	if err != nil {
		return nil, err
	}
	live, err := Live(p)
	if err != nil {
		return nil, err
	}
	return Toasts(p.Context, append(result.data, inertia.Prop{Name: "live", Value: live}), result.toasts...)
}

// caught is the message of an exception that PHP shows as a toast. ok is false for a defect or a lost connection.
func caught(err error) (text string, ok bool) {
	var (
		refused webauth.Refusal
		start   *dbstart.StartError
	)
	if text, ok := lifecycle.Message(err); ok {
		return text, true
	}
	switch {
	case errors.As(err, &refused):
		return string(refused), true
	case errors.As(err, &start):
		return start.Message, true
	}
	return webaction.Message(err)
}

// missingServer is what PHP says when it calls $resource->destination->server->method() without a server.
func (p *Page) missingServer(method string) (string, error) {
	destination, err := cloneresource.DestinationOf(p.Unit, p.Record)
	if err != nil {
		return "", err
	}
	if destination == nil {
		return noServer, nil
	}
	return "Call to a member function " + method + "() on null", nil
}

func deploy(p *Page, force bool) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	managed, err := p.configLink()
	if err != nil {
		return outcome{}, err
	}
	pack := p.Record.Text("build_pack")
	if pack == "dockercompose" && p.Record.Raw("docker_compose_raw") == nil && managed == nil {
		return say("error", "Failed to deploy", "Please load a Compose file first.")
	}
	host, err := p.Host()
	if err != nil {
		return outcome{}, err
	}
	if host == nil {
		text, err := p.missingServer("isSwarm")
		return outcome{toasts: []Toast{{"error", "Error", phpvalue.EscapeHTML(text)}}}, err
	}
	if host.Swarm && p.Record.Text("docker_registry_image_name") == "" {
		return say("error", "Failed to deploy.", "To deploy to a Swarm cluster you must set a Docker image name first.")
	}
	return p.queueDeployment(deployqueue.Request{Force: force}, "error")
}

func restartApplication(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	host, err := p.Host()
	if err != nil {
		return outcome{}, err
	}
	if host == nil {
		destination, err := cloneresource.DestinationOf(p.Unit, p.Record)
		text := noServer
		if destination != nil {
			text = `Attempt to read property "id" on null`
		}
		return outcome{toasts: []Toast{{"error", "Error", phpvalue.EscapeHTML(text)}}}, err
	}
	return p.queueDeployment(deployqueue.Request{RestartOnly: true}, "success")
}

func (p *Page) queueDeployment(r deployqueue.Request, skipped string) (outcome, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return outcome{}, err
	}
	if r.Application, err = models.Of[models.Application](p.Record); err != nil {
		return outcome{}, err
	}
	r.UUID = uuid
	result, err := deployqueue.Queue(p.Unit, r)
	if apiwrite.IsDenied(err) {
		return say("error", "Failed to deploy.", deployqueue.BuildServerMessage)
	}
	if missing, ok := errors.AsType[*deployqueue.MissingImage](err); ok {
		title := "Failed to deploy."
		if r.RestartOnly {
			title = "Failed to deploy" // As PHP.
		}
		return say("error", title, phpvalue.EscapeHTML(missing.Message)+`<br>More information here: <a target="_blank" class="underline" href="`+missing.Docs+`">documentation</a>`)
	}
	if err != nil {
		return outcome{}, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return say("error", "Deployment queue full", phpvalue.EscapeHTML(result.Message))
	case deployqueue.StatusSkipped:
		return say(skipped, "Deployment skipped", phpvalue.EscapeHTML(result.Message))
	}
	return answer("redirect", p.Link("deployment.show", "deployment_uuid", uuid))
}

// startStop is StopProgress::start(). The first record wins.
func (p *Page) startStop(seconds int) error {
	cache, err := p.Unit.Cache()
	if err != nil {
		return err
	}
	key := fmt.Sprintf("stop-progress:%s:%d", p.Record.Model.Class, p.Record.ID())
	value := fmt.Sprintf(`a:2:{s:10:"started_at";i:%d;s:7:"timeout";i:%d;}`, p.Unit.Now().Unix(), seconds)
	return addRaw(p, cache, key, value, time.Duration(seconds+120)*time.Second)
}

func addRaw(p *Page, cache remote.Cache, key, value string, ttl time.Duration) error {
	store, ok := cache.(remote.RedisCache)
	if !ok {
		return errors.New("no cache")
	}
	return store.Values.SetNX(p.Unit.Ctx, store.Prefix+key, value, ttl).Err()
}

// stop shows the countdown of the stop and queues it.
func (p *Page) stop(seconds int, queue func() error) error {
	if err := p.startStop(seconds); err != nil {
		return err
	}
	if err := queue(); err != nil {
		return err
	}
	return p.auditUI("stopped")
}

// stopOptions also stop a stopped resource: "Force Cleanup Containers" of a service does that.
func (p *Page) stopOptions() lifecycle.StopOptions {
	return lifecycle.StopOptions{DockerCleanup: p.cleanup(), Always: true}
}

func (p *Page) cleanup() bool { return p.Form().Boolean("docker_cleanup", true) }

// auditUI writes ui.<type>.<verb> with the ids of the resource.
func (p *Page) auditUI(verb string) error {
	return p.Unit.Audit("ui."+p.Type+"."+verb, apiwrite.M("team_id", p.TeamID, p.Type+"_uuid", p.Record.UUID(), p.Type+"_name", p.Record.Get("name")))
}

func stopApplication(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	settings, err := p.Settings()
	if err != nil {
		return outcome{}, err
	}
	var period int64
	if settings != nil && settings.StopGracePeriod != nil {
		period = *settings.StopGracePeriod
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return outcome{}, err
	}
	if err := p.stop(stopping.GracePeriod(period), func() error {
		lifecycle.StopApplication(p.Unit, app, p.cleanup())
		return nil
	}); err != nil {
		return outcome{}, err
	}
	return say("info", "Info", "Gracefully stopping application.<br/>It could take a while depending on the application.")
}

type startNow func(dbstart.Deps, context.Context, *dbstart.Database) (int64, string, error)

func startDatabase(p *Page, start startNow, verb string, toasts ...Toast) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	host, err := p.destinationHost()
	if err != nil {
		return outcome{}, err
	}
	if host == nil {
		text, err := p.missingServer("isFunctional")
		return outcome{toasts: []Toast{{"error", "Error", phpvalue.EscapeHTML(text)}}}, err
	}
	// The start uses its own transactions, so it must not wait for the rows of this one.
	if err := p.Unit.Commit(); err != nil {
		return outcome{}, err
	}
	env, err := webaction.Environment(p.Context)
	if err != nil {
		return outcome{}, err
	}
	deps := dbstart.Deps{Env: env}
	database, err := dbstart.Load(p, deps, strings.TrimPrefix(p.Record.Model.Class, `App\Models\`), p.Record.ID())
	if err != nil {
		return outcome{}, err
	}
	id, reason, err := start(deps, p, database)
	if err != nil {
		return outcome{}, err
	}
	if err := p.Unit.Refresh(p.Record); err != nil {
		return outcome{}, err
	}
	if reason != "" {
		return say("error", "Error", phpvalue.EscapeHTML(reason))
	}
	return outcome{toasts, inertia.P("activityId", id)}, p.auditUI(verb)
}

func stopDatabase(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	if err := p.stop(30, func() error { return lifecycle.StopDatabase(p.Unit, p.Record, p.stopOptions()) }); err != nil {
		return outcome{}, err
	}
	return say("info", "Info", "Gracefully stopping database.")
}

func stopService(p *Page) (outcome, error) {
	if err := p.Authorize("stop"); err != nil {
		return outcome{}, err
	}
	var containers int
	if err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, `SELECT (SELECT count(*) FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL)
 + (SELECT count(*) FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL)`, p.Record.ID()).Scan(&containers); err != nil {
		return outcome{}, err
	}
	seconds := 30
	if containers > 5 {
		seconds = 10
	}
	service, err := models.Of[models.Service](p.Record)
	if err != nil {
		return outcome{}, err
	}
	return outcome{}, p.stop(seconds, func() error { return lifecycle.StopService(p.Unit, service, p.stopOptions()) })
}

func restartPlan(p *Page) (outcome, error) {
	if err := p.Authorize("view"); err != nil {
		return outcome{}, err
	}
	builds, reasons := false, []any{}
	var outdated any
	if p.Record.Text("build_pack") != "dockerimage" {
		change, err := application.PendingChange(p.Unit, p.Record)
		if err != nil {
			return outcome{}, err
		}
		if found := change.BuildReasons(); len(found) > 0 {
			reasons = found
		}
		builds = change.RequiresBuild()
		if !builds {
			app, err := models.Of[models.Application](p.Record)
			if err != nil {
				return outcome{}, err
			}
			commit, err := deployqueue.RestartCommit(p.Unit, app)
			if err != nil {
				return outcome{}, err
			}
			if commit == "" {
				commit = app.GitCommitSha
			}
			if commit == "" {
				commit = "HEAD"
			}
			host, err := p.destinationHost()
			if err != nil {
				return outcome{}, err
			}
			if host != nil {
				reason, err := application.OutdatedImageReason(p.Unit, p.Record, commit, host.ID)
				if err != nil {
					return outcome{}, err
				}
				if reason != "" {
					builds = true
					outdated = reason
				}
			}
		}
	}
	return answer("restartPlan", inertia.P("builds", builds, "reasons", reasons, "outdatedImageReason", outdated))
}

func reopen(p *Page) (outcome, error) {
	if err := p.Authorize("view"); err != nil {
		return outcome{}, err
	}
	activity, err := p.runningActivity()
	if err != nil {
		return outcome{}, err
	}
	if activity != nil {
		return answer("activityId", activity)
	}
	noun := "operation"
	if p.Type == "service" {
		noun = "deployment"
	}
	return say("info", "Info", "No "+noun+" is currently running.")
}

// runService starts the service, or tells that another start runs. event is the audit event.
func (p *Page) runService(event string, o services.Options) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	service, err := models.Of[models.Service](p.Record)
	if err != nil {
		return outcome{}, err
	}
	id, err := lifecycle.DeployService(&apiwrite.Call{Unit: p.Unit, R: p.R}, service, o)
	if refused, ok := errors.AsType[*lifecycle.Refusal](err); ok {
		return say("error", "Error", refused.Message)
	}
	if err != nil {
		return outcome{}, err
	}
	if event != "" {
		if err := p.auditUI(event); err != nil {
			return outcome{}, err
		}
	}
	return answer("activityId", id)
}

func startService(p *Page) (outcome, error) {
	return p.runService("started", services.Options{Pull: true})
}

// forceDeployService also starts a service whose last start hangs. PHP writes no audit event for it.
func forceDeployService(p *Page) (outcome, error) {
	return p.runService("", services.Options{Pull: true, StopFirst: true, Force: true})
}

func restartService(p *Page, pull bool) (outcome, error) {
	return p.runService("restarted", services.Options{Pull: pull, StopFirst: true})
}
