package deploy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

// failedCleanupDelay lets the finally block of handle() finish, because failed() runs before it.
const failedCleanupDelay = 10 * time.Minute

// Run runs a deployment.
func Run(ctx context.Context, deps *live.Deps, id int64) (err error) {
	d := newDeployment(ctx, deps, id)
	if thrown := attemptRun(d.construct); thrown != nil {
		if errors.Is(thrown, live.ErrMissingModel) || ctx.Err() != nil {
			return thrown
		}
		return deps.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := deployqueue.Fail(u, id, "Deployment could not be started: "+thrown.Error())
			return err
		})
	}
	limited, cancel := context.WithTimeoutCause(ctx, d.timeout, errTimeout)
	defer cancel()
	d.ctx = limited
	fresh := d.core
	d.remember()

	err = attemptRun(func() { d.handle(fresh) })
	if limited.Err() == nil {
		return err
	}
	// The deployment took too long, or the worker stops. As in PHP nothing else of it runs, only failed().
	settling, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer stop()
	cause := context.Cause(limited)
	thrown := &exception{kind: timedOut, message: "The deployment has timed out."}
	if !errors.Is(cause, errTimeout) {
		thrown = &exception{message: "The worker stopped before the deployment ended."}
	}
	d.ctx = settling
	if err := attemptRun(func() { d.failed(fresh, thrown) }); err != nil {
		log.Printf("deploy: cannot record the failure of deployment %d", id)
	}
	return &Failed{thrown}
}

// errTimeout ends a deployment after dynamic_timeout seconds.
var errTimeout = errors.New("the deployment took too long")

// Failed is the error of a deployment whose failure is recorded already.
type Failed struct{ cause error }

func (f *Failed) Error() string { return f.cause.Error() }

// attemptRun turns every panic of a step into its error.
func attemptRun(step func()) (err error) {
	defer func() {
		switch p := recover().(type) {
		case nil:
		case *exception:
			err = p
		case aborted:
			err = p.err
		default:
			panic(p)
		}
	}()
	step()
	return nil
}

// handle is handle() of the job. fresh is the state that failed() starts from.
func (d *deployment) handle(fresh core) {
	// As in PHP, an error in failed(), for example of a deployment that a user cancelled, changes nothing after it.
	record := func(e *exception) { _ = attempt(func() { d.failed(fresh, e) }) }
	fail := func(e *exception) {
		record(e)
		panic(aborted{&Failed{e}})
	}
	if d.endedBeforeStart() {
		return
	}
	if e := attempt(func() {
		d.ensureWebhookPreviewDeploymentsAreEnabled()
		d.validateEnvironmentVariableKeys(false)
		d.warnAboutPreviewVariablesNotPassed()
		d.ensureRegistryImageForMultipleServers()
		d.ensureImageForBuildServer()
		d.ensureRegistryImageIsNotShared()
		d.warnAboutVolumesOnMultipleServers()
		d.warnAboutMixedProxiesOnMultipleServers()
	}); e != nil {
		fail(e)
	}
	worker, err := os.Hostname()
	d.check(err)
	// A conditional update, so a cancel or an end after the check above is not overwritten.
	_, err = d.DB.ExecContext(d.ctx, "UPDATE application_deployment_queues SET status='in_progress',horizon_job_worker=$2,updated_at=$3 WHERE id=$1 AND status IN ('queued','in_progress')", d.id, worker, phptime.DateTime(d.Now()))
	d.check(err)
	if d.endedBeforeStart() {
		return
	}
	d.recheckServer()
	if !d.server.Functional() {
		d.line("Server is not functional.")
		fail(&exception{message: "Server is not functional."})
	}

	if d.pullRequest != 0 && d.preview != nil {
		var queued []string
		err := d.Write.InTx(d.ctx, func(u *apiwrite.Unit) (err error) {
			queued, err = dns.New(u).QueuePreviewRecords(d.preview.ID, d.team)
			return err
		})
		if err != nil {
			d.warn("Warning: The DNS records of the preview could not be configured.")
		} else {
			for _, hostname := range queued {
				d.line("Adding DNS record for %s.", hostname)
			}
		}
	}
	waitsForApproval := false
	thrown := attempt(func() {
		if target := d.application.Text("dockerfile_target_build"); php.Truthy(target) {
			if !dockerTarget.MatchString(target) {
				throw(runtimeError("Invalid dockerfile_target_build: contains forbidden characters."))
			}
			d.buildTarget = " --target " + target + " "
		}
		d.customRepository = d.gitURL()
		d.selectBuildServer()
		if !d.useBuildServer && d.buildServerID() != nil {
			// The reserved build server builds nothing, so this deployment must not use its build slot or approve build settings.
			d.updateRow("build_server_id", nil)
		}
		d.addHosts = d.networkHostFlags()
		d.detectBuildKit()
		d.decide()
	})
	if thrown != nil && thrown.kind == approvalRequired {
		// The status changes after the cleanup below: commands stop when the deployment is cancelled.
		waitsForApproval, thrown = true, nil
	}
	if thrown != nil {
		if d.pullRequest != 0 && d.githubApp() {
			d.updatePullRequest("error")
		}
		record(thrown)
	}
	d.finish(waitsForApproval)
	if thrown != nil {
		panic(aborted{&Failed{thrown}})
	}
}

// finish is the finally block of handle(). Its errors never change the result of the deployment.
func (d *deployment) finish(waitsForApproval bool) {
	if e := attempt(func() {
		d.updateRow("finished_at", d.Now())
	}); e != nil {
		log.Printf("deploy: cannot store the end of deployment %d", d.id)
	}
	if e := attempt(func() {
		if d.useBuildServer {
			d.server = d.buildServer
		} else if !waitsForApproval {
			// An unapproved checkout must not reach the configuration directory.
			d.writeConfigurations(false)
		}
	}); e != nil {
		d.warn("%s", "Warning: Failed to write deployment configurations: "+e.message)
	}
	if e := attempt(func() {
		d.line("%s", "Gracefully shutting down build container: "+d.uuid)
		d.stopHelper(d.uuid)
	}); e != nil {
		log.Printf("deploy: cannot stop the build container of deployment %d", d.id)
	}
	if e := attempt(func() {
		d.dispatch(handoff.Job{Class: `App\Events\ServiceStatusChanged`, Args: handoff.Args{"teamId": d.team}})
	}); e != nil {
		log.Printf("deploy: cannot broadcast the end of deployment %d", d.id)
	}
	if waitsForApproval {
		d.transition(deployqueue.Cancelled)
	}
}

// decide is decide_what_to_do().
func (d *deployment) decide() {
	app := d.application
	switch {
	case d.restartOnly:
		d.justRestart()
		return
	case d.buildPack == "dockerimage":
		d.deployDockerImage()
	case yes(app, "is_archive_source"):
		d.deployStaticArchive()
	case d.pullRequest != 0:
		d.deployPullRequest()
	case php.Truthy(app.Text("dockerfile")):
		d.deploySimpleDockerfile()
	case d.buildPack == "dockercompose":
		d.deployCompose()
	case d.buildPack == "dockerfile":
		d.deployDockerfile()
	case d.buildPack == "static":
		d.deployStatic()
	case d.buildPack == "nixpacks":
		d.deployNixpacks()
	case d.buildPack == "railpack":
		d.deployRailpack()
	default:
		throw(failure("Unsupported build pack: %s", d.buildPack))
	}
	d.afterDeployment()
}

// afterDeployment is post_deployment(). The deployment is finished first, so no later error can fail it.
func (d *deployment) afterDeployment() {
	d.transition(deployqueue.Finished)
	d.linkReusedScans()
	quiet := func(what string, step func()) {
		if attempt(step) != nil {
			log.Printf("deploy: %s of deployment %d failed", what, d.id)
		}
	}
	quiet("the container check", func() {
		d.dispatch(handoff.Job{Class: `App\Actions\Docker\GetContainersStatus`, Args: handoff.Args{"server": handoff.Model("Server", d.server.ID)}})
	})
	if d.pullRequest != 0 && d.githubApp() {
		quiet("the pull request update", func() { d.updatePullRequest("finished") })
	}
	quiet("the post-deployment command", d.postDeploymentCommand)
	if d.pullRequest == 0 && yes(d.application, "is_maintenance_enabled") {
		quiet("the maintenance page update", d.syncMaintenancePage)
	}
	d.dispatchScanAfterStart()
	d.refreshSecurity()
}

func (d *deployment) checkForCancellation() {
	if d.status() == deployqueue.Cancelled {
		d.line("Deployment cancelled by user, stopping execution.")
		throw(&exception{kind: deploymentFailed, message: "Deployment cancelled by user", code: cancelledCode})
	}
}

// startDeployPhase marks that the deployment starts to change containers. From here on, a newer webhook deployment does
// not cancel it. The update is conditional, so exactly one of them wins.
func (d *deployment) startDeployPhase() {
	now := phptime.DateTime(d.Now())
	_, err := d.DB.ExecContext(d.ctx, "UPDATE application_deployment_queues SET deploy_started_at=$2,updated_at=$2 WHERE id=$1 AND status='in_progress' AND deploy_started_at IS NULL", d.id, now)
	d.check(err)
	d.checkForCancellation()
	d.startNext() // The build slot is free now.
}

// endedBeforeStart stops a deployment that was cancelled or ended while its job waited in the queue.
func (d *deployment) endedBeforeStart() bool {
	switch status := d.status(); status {
	case deployqueue.Cancelled:
		d.line("Deployment was cancelled before starting.")
		d.afterCancel()
		return true
	case deployqueue.Queued, deployqueue.InProgress:
		return false
	default:
		d.line("%s", "The deployment is already "+status+", so it does not run.")
		return true
	}
}

// terminal is isInTerminalState(). It throws for a cancelled deployment.
func (d *deployment) terminal() bool {
	switch d.status() {
	case deployqueue.Finished, deployqueue.Failed:
		return true
	case deployqueue.Cancelled:
		d.line("Deployment cancelled by user, stopping execution.")
		d.afterCancel()
		throw(&exception{kind: deploymentFailed, message: "Deployment cancelled by user", code: cancelledCode})
	}
	return false
}

func (d *deployment) parent() string { return phpvalue.OrEmpty(d.row.ParentDeploymentUUID) }

// afterCancel sends the notification of a multi-server deployment when this was its last server.
func (d *deployment) afterCancel() {
	if e := attempt(d.removeFromDetachedServer); e != nil {
		d.sideEffectFailed("Removing the new container from a removed server failed", e)
	}
	if !php.Blank(d.parent()) {
		d.notifyMultiServer(d.parent())
	}
}

// removeFromDetachedServer removes the new containers when the application left the additional server during the deployment. A
// start command that runs outside the helper continues after the cancel, so its container can appear after the others stopped.
func (d *deployment) removeFromDetachedServer() {
	if !d.isAdditionalServer || d.pullRequest != 0 || d.mainServer.swarm() || d.containerName == "" {
		return
	}
	uses := false
	d.tx(func(u *apiwrite.Unit) (err error) {
		uses, err = u.Exists(`applications a JOIN standalone_dockers s ON s.server_id=$2 AND (a.destination_id=s.id AND a.destination_type=$3
 OR EXISTS (SELECT 1 FROM additional_destinations d WHERE d.application_id=a.id AND d.standalone_docker_id=s.id)) WHERE a.id=$1`,
			d.application.ID(), d.mainServer.ID, apiwrite.ModelOf("standalone_docker").Class)
		return err
	})
	if uses {
		return
	}
	for _, name := range d.newContainerNames() {
		d.instantWith(d.mainServer, remote.Opts{IgnoreErrors: true}, stopping.RemoveCommandWithTimeout(name))
	}
}

// transition is transitionToStatus(), the only place that changes the status.
func (d *deployment) transition(status string) {
	if d.terminal() {
		return
	}
	d.updateRow("status", status)
	// The status is stored. An error after it cannot flip the status or keep the next deployment waiting.
	if e := attempt(func() {
		switch status {
		case deployqueue.Finished:
			d.succeeded()
		case deployqueue.Failed:
			if !php.Blank(d.parent()) {
				d.notifyMultiServer(d.parent())
			} else {
				d.notify("DeploymentFailed", d.uuid, d.id)
			}
		}
	}); e != nil {
		d.sideEffectFailed("Post-"+status+" actions failed", e)
	}
	d.startNext()
}

// startNext starts the deployments that waited for this one or for its build slot.
func (d *deployment) startNext() {
	if e := attempt(func() {
		app := d.applicationModel()
		d.tx(func(u *apiwrite.Unit) error { return deployqueue.Advance(u, app, d.row.ServerID) })
	}); e != nil {
		d.sideEffectFailed("Starting the next queued deployment failed", e)
	}
}

func (d *deployment) sideEffectFailed(what string, e *exception) {
	log.Printf("deploy: %s for deployment %d", what, d.id)
	_ = attempt(func() { d.warn("%s", "Warning: "+what+": "+e.message) })
}

// updateRow is $application_deployment_queue->update() of one column, with the model events.
func (d *deployment) updateRow(field string, value any) {
	d.tx(func(u *apiwrite.Unit) error {
		if err := models.Refresh(u.Ctx, d.row); err != nil {
			return err
		}
		return models.Update(u.Ctx, d.row, apiwrite.M(field, value))
	})
}

// succeeded is handleSuccessfulDeployment().
func (d *deployment) succeeded() {
	// A status check can read the old restart counts of the containers at any time, so the job resets them.
	state := apiwrite.M("restart_count", 0, "last_restart_at", nil, "last_restart_type", nil, "restart_limit_reached", false)
	if d.pullRequest == 0 {
		d.tx(func(u *apiwrite.Unit) error {
			compose := d.application.Raw("docker_compose_raw")
			if err := u.Refresh(d.application); err != nil {
				return err
			}
			// This is the next save of the application after readRawComposeFile().
			if d.buildPack == "dockercompose" && d.rawCompose() {
				state.Set("docker_compose_raw", compose)
			}
			if err := d.application.Fill(state); err != nil {
				return err
			}
			return u.Save(d.application)
		})
	} else if d.preview != nil {
		d.tx(func(u *apiwrite.Unit) error {
			if err := models.Refresh(u.Ctx, d.preview); err != nil {
				return err
			}
			return models.Update(u.Ctx, d.preview, state)
		})
	}
	if e := attempt(func() {
		d.tx(func(u *apiwrite.Unit) error {
			if err := u.Refresh(d.application); err != nil {
				return err
			}
			if err := models.Refresh(u.Ctx, d.row); err != nil {
				return err
			}
			return application.MarkDeploymentApplied(u, d.application, d.row, d.startedWith)
		})
	}); e != nil {
		log.Printf("deploy: cannot store the configuration of deployment %d", d.id)
	}
	d.dispatch(handoff.Job{Class: `App\Events\ApplicationConfigurationChanged`, Args: handoff.Args{"teamId": d.team}})
	if !php.Blank(d.parent()) {
		d.notifyMultiServer(d.parent())
		return
	}
	queued := 0
	if !d.onlyThisServer {
		queued = d.deployToAdditionalDestinations()
	}
	if queued == 0 {
		class := "DeploymentSuccess"
		if d.cached("multi-server-deployment-not-queued:" + d.uuid) {
			class = "DeploymentFailed"
		}
		d.notify(class, d.uuid, d.id)
		return
	}
	d.check(d.env.Cache.Put(d.ctx, "multi-server-deployment-queued:"+d.uuid, "1", 24*time.Hour))
	d.notifyMultiServer(d.uuid)
}

func (d *deployment) cached(key string) bool {
	_, found, err := d.env.Cache.Get(d.ctx, key)
	d.check(err)
	return found
}

// notifyMultiServer sends one notification for all servers of a deployment when the last one ended.
func (d *deployment) notifyMultiServer(parent string) {
	if !d.cached("multi-server-deployment-queued:" + parent) {
		return
	}
	failed := ""
	running := false
	var parentID int64
	d.tx(func(u *apiwrite.Unit) error {
		rows, err := models.List[models.ApplicationDeploymentQueue](u.Ctx, "id", "parent_deployment_uuid=$1", parent)
		if err != nil {
			return err
		}
		for _, row := range rows {
			switch row.Status {
			case deployqueue.Finished:
			case deployqueue.Failed, deployqueue.Cancelled:
				if failed == "" {
					failed = row.DeploymentUUID
				}
			default:
				running = true
			}
		}
		parents, err := models.Pluck[models.ApplicationDeploymentQueue, int64](u.Ctx, "id", "id", "deployment_uuid=$1", parent)
		if err == nil && len(parents) > 0 {
			parentID = parents[0]
		}
		return err
	})
	if running {
		return
	}
	first, err := d.env.Cache.Add(d.ctx, "multi-server-deployment-notified:"+parent, "1", 24*time.Hour)
	d.check(err)
	if !first {
		return
	}
	// A server that was not queued has no deployment. The log of the main deployment tells why.
	if failed == "" && d.cached("multi-server-deployment-not-queued:"+parent) {
		failed = parent
	}
	if failed != "" {
		d.notify("DeploymentFailed", failed, parentID)
	} else {
		d.notify("DeploymentSuccess", parent, parentID)
	}
}

// notify sends a notification to the team. queue is the deployment with the commit message, 0 without one.
func (d *deployment) notify(class, uuid string, queue int64) {
	args := handoff.Args{"notifiable": handoff.Model("Team", d.team), "application": handoff.Model("Application", d.application.ID()), "deployment_uuid": uuid}
	if d.preview != nil {
		args["preview"] = handoff.Model("ApplicationPreview", d.preview.ID)
	}
	if queue != 0 {
		args["deployment"] = handoff.Model("ApplicationDeploymentQueue", queue)
	}
	d.dispatch(handoff.Job{Class: `App\Notifications\Application\` + class, Args: args})
}

// remember keeps the name of the new container, for failed() of a deployment whose worker died.
func (d *deployment) remember() {
	d.check(d.env.Cache.Put(d.ctx, "go-deployment-container:"+d.uuid, d.containerName, d.timeout+time.Hour))
}

// Died is failed() for a deployment whose worker stopped without a result.
func Died(ctx context.Context, deps *live.Deps, id int64, cause error) error {
	d := newDeployment(ctx, deps, id)
	return attemptRun(func() {
		d.construct()
		if live.Attempt(ctx) > 1 && d.row.Status != deployqueue.InProgress && d.row.Status != deployqueue.Queued {
			return // The start of Coolify ended the deployment of the stopped worker, with the reason in its log.
		}
		if name, found, err := d.env.Cache.Get(ctx, "go-deployment-container:"+d.uuid); err == nil && found {
			d.containerName = name
		}
		d.failed(d.core, &exception{message: cause.Error()})
	})
}

// failed is failed() of the job. It runs with the state of the constructor and with models that it reads again.
func (d *deployment) failed(fresh core, cause *exception) {
	f := newDeployment(d.ctx, d.Deps, d.id)
	f.core, f.batch = fresh, d.batch
	f.tx(func(u *apiwrite.Unit) error {
		row, err := models.Find[models.ApplicationDeploymentQueue](u.Ctx, d.id)
		if err != nil || row == nil {
			return err
		}
		f.row = row
		app, err := applicationOf(u, f.row, true)
		if err != nil || app == nil {
			return err
		}
		f.application = app
		f.setting, err = models.Load[models.ApplicationSetting](u.Ctx, "application_id=$1", app.ID())
		return err
	})
	if f.row == nil {
		return // The application was deleted in the meantime, with its deployments.
	}
	f.log = deployqueue.LogOf(f.row)
	f.transition(deployqueue.Failed)
	// A failed remote command can store the status with a query update, which fires no model event.
	if e := attempt(func() { f.tx(func(u *apiwrite.Unit) error { return deployqueue.SyncGithub(u, f.row) }) }); e != nil {
		f.sideEffectFailed("Queueing the GitHub deployment sync failed", e)
	}
	f.queueHelperCleanup()

	message := cause.message
	if !php.Truthy(message) {
		message = "Unknown error occurred"
	}
	line := strings.Repeat("=", 40)
	f.warn("%s", line)
	switch {
	case cause.kind == timedOut:
		f.warn("%s", fmt.Sprintf("Deployment failed: Timeout of %d seconds exceeded. Increase the deployment timeout in the Server settings (Advanced > Builds).", int(fresh.timeout/time.Second)))
	case cause.logged:
		f.warn("Deployment failed.")
	case cause.detail != "":
		f.warn("%s", "Deployment failed: "+cause.summary)
		f.entry(deployqueue.Entry{Text: cause.detail, Error: true, Sensitive: true})
	default:
		f.warn("%s", "Deployment failed: "+message)
	}
	hidden := func(text string) { f.entry(deployqueue.Entry{Text: text, Error: true, Hidden: true}) }
	hidden("Error code: " + fmt.Sprint(cause.code))
	hidden("Location: Go worker")
	if previous := cause.previous; previous != nil {
		hidden("Caused by:")
		message := previous.message
		if !php.Truthy(message) {
			message = "No message"
		}
		hidden("  " + message)
		hidden("  at Go worker")
	}
	f.warn("%s", line)

	// cancelledCode also means that the push to the registry failed. The new container is then the one that runs.
	if f.buildPack == "dockercompose" || cause.code == cancelledCode {
		return
	}
	switch {
	case f.setting.IsConsistentContainerNameEnabled || f.pullRequest != 0:
		// The failed deployment can have the name of the container that already runs.
	case f.newVersionHealthy():
		f.warn("Deployment failed after the new version became healthy. Keeping the new version of your application running.")
	default:
		f.warn("Deployment failed. Removing the new version of your application.")
		for _, name := range f.newContainerNames() {
			f.removeContainer(name)
		}
	}
}

// queueHelperCleanup removes the helper later. A worker that kills the job skips the finally block of handle(), so the
// helper keeps running, on the deployment server or on the build server.
func (d *deployment) queueHelperCleanup() {
	if e := attempt(func() {
		var ids []int64
		d.tx(func(u *apiwrite.Unit) (err error) {
			server := idOr(d.row.ServerID, 0)
			ids, err = models.Pluck[models.Server, int64](u.Ctx, "id", "id", "id IN ($1,$2)", server, idOr(d.row.BuildServerID, server))
			return err
		})
		for _, id := range ids {
			d.dispatch(handoff.Job{Class: `App\Jobs\CleanupHelperContainersJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}, Delay: failedCleanupDelay})
		}
	}); e != nil {
		d.sideEffectFailed("Queueing the helper container cleanup failed", e)
	}
}

func idOr(id *int64, other int64) int64 {
	if id == nil {
		return other
	}
	return *id
}

func newDeployment(ctx context.Context, deps *live.Deps, id int64) *deployment {
	return &deployment{
		Deps: deps, ctx: ctx, id: id, saved: map[string]string{}, buildArgs: php.NewArray(), nixpacksPlanJSON: php.NewArray(),
		serverUser: "root", serverUserHome: "/root",
		env: deps.ServerEnv(),
	}
}
