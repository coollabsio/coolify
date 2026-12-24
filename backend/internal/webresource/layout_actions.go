package webresource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwriteservices"
	"app/internal/application"
	"app/internal/cloneresource"
	"app/internal/compose"
	"app/internal/dbstart"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webservers"
)

// layoutRoutes are the endpoints of components/resource/ResourceLayout.svelte: ResourceLayoutController.
var layoutRoutes = map[string]webauth.Handler{
	"resource.layout.status": layoutEndpoint(func(p *Page) (*webauth.Response, error) {
		live, err := Live(p)
		if err != nil {
			return nil, err
		}
		return p.JSON(http.StatusOK, live)
	}),
	"resource.layout.check":  layoutEndpoint(checkContainers),
	"resource.layout.star":   layoutEndpoint(toggleStar),
	"resource.layout.action": openLayout(headingAction),
}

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
	class, id := p.Record.Model.Class, p.Record.ID()
	removed, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM stars WHERE user_id=$1 AND starrable_type=$2 AND starrable_id=$3", p.User.ID, class, id)
	if err != nil {
		return nil, err
	}
	count, err := removed.RowsAffected()
	if err == nil && count == 0 {
		_, err = p.Unit.Tx.ExecContext(p.Unit.Ctx, `INSERT INTO stars(user_id,starrable_type,starrable_id,position,created_at,updated_at)
 SELECT $1,$2,$3,COALESCE(MAX(position),-1)+1,$4,$4 FROM stars WHERE user_id=$1 ON CONFLICT DO NOTHING`,
			p.User.ID, class, id, p.Unit.Now().UTC().Format(time.DateTime))
	}
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("starred", count == 0))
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
	"application.checked":                    func(*Page) (outcome, error) { return outcome{}, nil },
	"application.load-compose":               inPHP("Go does not load a Compose file for a page yet"),
	"database.start":                         func(p *Page) (outcome, error) { return startDatabase(p, dbstart.Deps.StartNow, "started") },
	"database.restart": func(p *Page) (outcome, error) {
		return startDatabase(p, dbstart.Deps.RestartNow, "restarted", Toast{"info", "Info", "Restarting database."})
	},
	"database.stop":            stopDatabase,
	"database.reopen":          reopen,
	"database.checked":         databaseChecked,
	"service.start":            startService,
	"service.force-deploy":     forceDeployService,
	"service.restart":          func(p *Page) (outcome, error) { return restartService(p, false) },
	"service.pull-and-restart": func(p *Page) (outcome, error) { return restartService(p, true) },
	"service.stop":             stopService,
	"service.reopen":           reopen,
	"service.checked":          serviceChecked,
}

func inPHP(reason string) func(*Page) (outcome, error) {
	return func(*Page) (outcome, error) { return outcome{}, Unported(reason) }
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
		result, err = say("error", "Error", E(text))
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
		refused refusal
		failed  *compose.Error
		secret  *secretmanager.Error
		start   *dbstart.StartError
	)
	switch {
	case errors.As(err, &refused):
		return string(refused), true
	case errors.As(err, &failed):
		return failed.Message, true
	case errors.As(err, &secret):
		return secret.Message, true
	case errors.As(err, &start):
		return start.Message, true
	case errors.Is(err, stopping.ErrNoServer):
		return err.Error(), true
	}
	return webservers.Message(err)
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

const (
	registryDocs = `<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/`
	docsEnd      = `">documentation</a>`

	manyServers = "Before deploying to multiple servers, you must first set a Docker image in the General tab." + registryDocs + "multiple-servers" + docsEnd
	buildServer = "To use a build server, you must first set a Docker image." + registryDocs + "build-server" + docsEnd
)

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
		return outcome{toasts: []Toast{{"error", "Error", E(text)}}}, err
	}
	if p.Record.Text("docker_registry_image_name") == "" {
		onBuildServer, err := p.setting("is_build_server_enabled")
		if err != nil {
			return outcome{}, err
		}
		extra, err := p.extraHosts()
		if err != nil {
			return outcome{}, err
		}
		switch {
		case host.Swarm:
			return say("error", "Failed to deploy.", "To deploy to a Swarm cluster you must set a Docker image name first.")
		case apiwrite.Bool(onBuildServer) && !slices.Contains([]string{"dockerimage", "dockercompose"}, pack):
			return say("error", "Failed to deploy.", buildServer)
		case len(extra) > 0:
			return say("error", "Failed to deploy.", manyServers)
		}
	}
	return p.queueDeployment(deployqueue.Request{Force: force}, "error")
}

func restartApplication(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	extra, err := p.extraHosts()
	if err != nil {
		return outcome{}, err
	}
	if len(extra) > 0 && p.Record.Text("docker_registry_image_name") == "" {
		return say("error", "Failed to deploy", manyServers)
	}
	return p.queueDeployment(deployqueue.Request{RestartOnly: true}, "success")
}

func (p *Page) queueDeployment(r deployqueue.Request, skipped string) (outcome, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return outcome{}, err
	}
	r.Application, r.UUID = p.Record, uuid
	result, err := deployqueue.Queue(p.Unit, r)
	if err != nil {
		return outcome{}, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return say("error", "Deployment queue full", E(result.Message))
	case deployqueue.StatusSkipped:
		return say(skipped, "Deployment skipped", E(result.Message))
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

func (p *Page) stop(class string, seconds int, args handoff.Args) error {
	if err := p.startStop(seconds); err != nil {
		return err
	}
	args[p.Type] = p.model()
	p.Unit.Dispatch(handoff.Job{Class: `App\Actions\` + class, Args: args})
	return p.auditUI("stopped")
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
	period, err := p.setting("stop_grace_period")
	if err != nil {
		return outcome{}, err
	}
	if err := p.stop(`Application\StopApplication`, stopping.GracePeriod(apiwrite.Int(period)), handoff.Args{"previewDeployments": false, "dockerCleanup": p.cleanup()}); err != nil {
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
		return outcome{toasts: []Toast{{"error", "Error", E(text)}}}, err
	}
	// The start uses its own transactions, so it must not wait for the rows of this one.
	if err := p.Unit.Commit(); err != nil {
		return outcome{}, err
	}
	env, err := webservers.Environment(p.Context)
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
		return say("error", "Error", E(reason))
	}
	return outcome{toasts, inertia.P("activityId", id)}, p.auditUI(verb)
}

func stopDatabase(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	// PHP passes the arguments of an older signature, so the choice for the cleanup reaches the restart count.
	if err := p.stop(`Database\StopDatabase`, 30, handoff.Args{"dockerCleanup": false, "resetRestartCount": p.cleanup()}); err != nil {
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
	return outcome{}, p.stop(`Service\StopService`, seconds, handoff.Args{"deleteConnectedNetworks": false, "dockerCleanup": p.cleanup()})
}

func restartPlan(p *Page) (outcome, error) {
	if err := p.Authorize("view"); err != nil {
		return outcome{}, err
	}
	builds, reasons := false, []any{}
	if p.Record.Text("build_pack") != "dockerimage" {
		change, err := application.PendingChange(p.Unit, p.Record)
		if err != nil {
			return outcome{}, err
		}
		if found := change.BuildReasons(); len(found) > 0 {
			reasons = found
		}
		builds = change.RequiresBuild()
	}
	return answer("restartPlan", inertia.P("builds", builds, "reasons", reasons))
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

func databaseChecked(p *Page) (outcome, error) {
	if err := p.Authorize("view"); err != nil {
		return outcome{}, err
	}
	if can, err := p.Can("update"); err != nil || !can {
		return outcome{}, err
	}
	status, err := p.status()
	if err != nil {
		return outcome{}, err
	}
	if strings.HasPrefix(status, "running") && p.Record.Raw("started_at") == nil {
		if err := p.Record.Fill(apiwrite.M("started_at", p.Unit.Now())); err != nil {
			return outcome{}, err
		}
		if err := p.Unit.Save(p.Record); err != nil {
			return outcome{}, err
		}
	}
	changed := p.Record.Raw("config_hash") == nil
	if !changed {
		if changed, err = p.configurationChanged(false); err != nil {
			return outcome{}, err
		}
	}
	if changed {
		_, err = p.configurationChanged(true)
	}
	return outcome{}, err
}

func serviceChecked(p *Page) (outcome, error) {
	if err := p.Authorize("view"); err != nil {
		return outcome{}, err
	}
	if p.Record.Raw("config_hash") != nil {
		return outcome{}, nil
	}
	_, err := p.configurationChanged(true)
	return outcome{}, err
}

// runService is StartService::run(). A service that only PHP can start gives Unported.
func (p *Page) runService(pull, stopFirst bool) (int64, error) {
	id, err := apiwriteservices.Run(&apiwrite.Call{Unit: p.Unit, R: p.R}, p.Record, pull, stopFirst)
	if reply, failed := apiwrite.Failure(err); failed && reply.Status == http.StatusNotImplemented {
		return 0, Unported("only PHP can start this service")
	}
	return id, err
}

func startService(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	id, err := p.runService(true, false)
	if err != nil {
		return outcome{}, err
	}
	if err := p.auditUI("started"); err != nil {
		return outcome{}, err
	}
	return answer("activityId", id)
}

func forceDeployService(p *Page) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	// PHP changes the status of the running activities only in memory, so they stay as they are.
	id, err := p.runService(true, true)
	if err != nil {
		return outcome{}, err
	}
	return answer("activityId", id)
}

func restartService(p *Page, pull bool) (outcome, error) {
	if err := p.Authorize("deploy"); err != nil {
		return outcome{}, err
	}
	running, err := p.runningActivity()
	if err != nil {
		return outcome{}, err
	}
	if running != nil {
		return say("error", "Error", "There is a deployment in progress.")
	}
	id, err := p.runService(pull, true)
	if err != nil {
		return outcome{}, err
	}
	if err := p.auditUI("restarted"); err != nil {
		return outcome{}, err
	}
	return answer("activityId", id)
}
