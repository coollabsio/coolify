// Package deployqueue ports bootstrap/helpers/applications.php: it admits
// deployments to the queue, applies the limits of applications and servers, and
// starts the next ones. API routes, live jobs and webhooks share it.
//
// Admission and start decide under row locks on the application and then the
// server, as PHP does, so PHP and Go can run at the same time. Queue, Advance,
// Start and Fail commit the open transaction of the unit before they lock and
// again before they return, so locks never pile up over several applications.
package deployqueue

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// Request holds the arguments of queue_application_deployment().
type Request struct {
	Application *models.Application
	UUID        string // From apiwrite.NewPublicID.
	PullRequest int64
	Commit      string

	Webhook, API, MCP bool // Who asks. None of them is the UI.

	Force          bool // force_rebuild
	RestartOnly    bool
	Rollback       bool
	SkipLimits     bool // no_questions_asked: also starts when the server is busy.
	OnlyThisServer bool
	WhileAttached  bool // Gives ErrDetached when the application no longer uses the destination.
	RejectBusy     bool // reject_if_server_busy
	GitType        *string
	ImageTag       *string // docker_registry_image_tag
	Destination    *apiwrite.Record
	Server         *models.Server
	ParentUUID     *string

	ApprovedConfiguration *apiwrite.Map // Captured when the user queued a clone.

	CancelPrevious Cancel
	BypassedBy     *int64 // scan_gate_bypassed_by
	PinnedImage    string // scan_gate_pinned_image
	WaitsForConfig func(*apiwrite.Unit, *models.Application) (bool, error)
}

// Cancel is CancelPreviousDeployments. The empty value cancels nothing.
type Cancel string

const (
	CancelNone     Cancel = "none"
	CancelQueued   Cancel = "queued"
	CancelBuilding Cancel = "building"
)

// Status is the outcome of Queue.
type Status string

const (
	StatusQueued  Status = "queued"
	StatusSkipped Status = "skipped"
	StatusFull    Status = "queue_full"
	StatusBusy    Status = "server_busy"
)

// Result is the answer of queue_application_deployment(). UUID is the existing
// deployment when Queue skipped a duplicate, and empty when none exists.
type Result struct {
	Status  Status
	Message string
	UUID    string
}

// Queue admits one deployment and starts it when the limits allow it. The
// returned error means that the deployment is not running. It is a MissingImage
// when the application needs a Docker image name first.
func Queue(u *apiwrite.Unit, r Request) (Result, error) {
	app := r.Application
	if r.Webhook && r.PullRequest == 0 && !r.Rollback && app.ConfigKey != nil {
		if r.WaitsForConfig == nil {
			return Result{}, errors.New("a webhook deployment of a managed application needs WaitsForConfig")
		}
		if waits, err := r.WaitsForConfig(u, app); err != nil || waits {
			return Result{Status: StatusSkipped, Message: "The deployment waits until coolify.json of this push is applied."}, err
		}
	}
	commit := r.Commit
	if r.RestartOnly && apiwrite.Blank(commit) && r.PullRequest == 0 {
		var err error
		if commit, err = RestartCommit(u, app); err != nil {
			return Result{}, err
		}
	}
	if !apiwrite.Bool(commit) {
		if commit = app.GitCommitSha; !apiwrite.Bool(commit) {
			commit = "HEAD"
		}
	}
	commit, err := GitRef(commit, "deployment commit")
	if err != nil {
		return Result{}, err
	}
	place, err := placement(u, r)
	if err != nil {
		return Result{}, err
	}
	if err := authorizeBuildServers(u, app, place.server); err != nil {
		return Result{}, err
	}
	refusal := "" // Of a webhook.
	if missing, err := CheckImage(u, app, place.server, r.PullRequest); err != nil {
		return Result{}, err
	} else if missing != nil {
		if !r.Webhook {
			return Result{}, missing
		}
		refusal = missing.Message
	} else if r.Webhook && u.Principal() == nil {
		if unapproved, err := UnapprovedBuild(u, app, place.server); err != nil {
			return Result{}, err
		} else if unapproved {
			refusal = UnapprovedBuildMessage
		}
	}
	configuration, err := QueuedConfiguration(u, app, place.server)
	if err != nil {
		return Result{}, err
	}
	if configuration == nil && !r.Webhook {
		configuration = r.ApprovedConfiguration
	}
	r.MCP = r.MCP || access.BridgeOf(u.Ctx) != nil
	r.API = r.API && !r.MCP

	if err := u.Commit(); err != nil {
		return Result{}, err
	}
	if err := lockApplicationAndServer(u, app.ID, place.server); err != nil {
		return Result{}, err
	}
	if r.WhileAttached {
		if err := lockAttached(u, app.ID, place.destination); err != nil {
			return Result{}, err
		}
	}
	if refused, err := admission(u, r, commit, place.server); err != nil || refused != nil {
		if err == nil {
			err = u.Commit()
			return *refused, err
		}
		return Result{}, err
	}
	var pinned any
	if r.PinnedImage != "" {
		pinned = apiwrite.M("repo_digest", r.PinnedImage)
	}
	attributes := apiwrite.M(
		"application_id", app.ID, "application_name", app.Name, "server_id", place.server, "server_name", place.serverName,
		"destination_id", place.destination, "deployment_uuid", r.UUID, "deployment_url", place.url, "pull_request_id", r.PullRequest,
		"docker_registry_image_tag", phpvalue.Nullable(r.ImageTag), "force_rebuild", r.Force, "is_webhook", r.Webhook, "is_api", r.API, "is_mcp", r.MCP,
		"restart_only", r.RestartOnly, "commit", commit, "rollback", r.Rollback, "git_type", phpvalue.Nullable(r.GitType), "only_this_server", r.OnlyThisServer,
		"parent_deployment_uuid", phpvalue.Nullable(r.ParentUUID), "scan_gate_bypassed_by", phpvalue.Nullable(r.BypassedBy), "scan_gate_result", pinned,
	)
	if configuration != nil {
		attributes.Set("configuration_snapshot", configuration)
	}
	deployment, err := models.Create[models.ApplicationDeploymentQueue](u.Ctx, attributes)
	if err != nil {
		return Result{}, err
	}
	if refusal != "" {
		return refuseWebhook(u, app, deployment, refusal)
	}
	old, err := cancelSuperseded(u, deployment, r.CancelPrevious)
	if err != nil {
		return Result{}, err
	}
	// After a cancelled build, CancelSupersededDeploymentJob starts the deployment once the build is stopped.
	start, changes := len(old.building) == 0, apiwrite.M()
	if start && !r.SkipLimits {
		if start, err = queuable(u, deployment, changes); err != nil {
			return Result{}, err
		}
	}
	if start {
		changes.Set("status", InProgress)
		if err := models.Update(u.Ctx, deployment, changes); err != nil {
			return Result{}, err
		}
	}
	if err := old.report(u, app, r.UUID, commit); err != nil {
		return Result{}, err
	}
	if u.HasActor() && !r.Webhook && !r.API && !r.MCP && !r.Rollback {
		event := "ui.application.deployed"
		if r.RestartOnly {
			event = "ui.application.restarted"
		}
		if err := u.Audit(event, apiwrite.M("application_uuid", app.UUID, "application_name", app.Name, "deployment_uuid", r.UUID, "force_rebuild", r.Force)); err != nil {
			return Result{}, err
		}
	}
	started := &dispatch{}
	if start {
		started.after(u, deployment)
	}
	if err := u.Commit(); err != nil {
		return Result{}, err
	}
	return Result{StatusQueued, "Deployment queued.", r.UUID}, started.err
}

// Job runs a deployment that is in progress. Its ID always is the same, so it runs only once when it is sent again.
func Job(deployment *models.ApplicationDeploymentQueue) handoff.Job {
	id := sha256.Sum256([]byte("deployment:" + deployment.DeploymentUUID))
	return handoff.Job{Class: `App\Jobs\ApplicationDeploymentJob`, Args: handoff.Args{"application_deployment_queue_id": deployment.ID},
		ID: fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])}
}

// dispatch starts ApplicationDeploymentJob as soon as the status is saved. The
// client can disconnect at that moment, and a deployment that stays in progress
// without a job would block every later one.
type dispatch struct{ err error }

func (d *dispatch) after(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue) {
	d.err = needsPreview(u, deployment)
	u.AfterCommit(func(ctx context.Context) error {
		switch {
		case d.err != nil:
		case u.Queue == nil:
			d.err = errors.New("no queue")
		default:
			d.err = u.Queue.Push(ctx, Job(deployment))
		}
		if d.err == nil {
			return nil
		}
		// The push can have used all the time of ctx.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return u.InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := Fail(u, deployment.ID, "Deployment could not be started: "+d.err.Error())
			return err
		})
	})
}

// needsPreview fails like the constructor of ApplicationDeploymentJob, which loads the preview.
func needsPreview(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue) error {
	if deployment.PullRequestID == 0 {
		return nil
	}
	found, err := models.Exists[models.ApplicationPreview](u.Ctx, "application_id=$1 AND pull_request_id=$2", apiwrite.Int(deployment.ApplicationID), deployment.PullRequestID)
	if err == nil && !found {
		err = errors.New(`No query results for model [App\Models\ApplicationPreview].`)
	}
	return err
}

type place struct {
	server      int64
	serverName  string
	destination int64
	url         string
}

func placement(u *apiwrite.Unit, r Request) (p place, err error) {
	destination, server := r.Destination, r.Server
	if destination == nil {
		if destination, err = destinationOf(u, r.Application); err != nil {
			return p, err
		}
	}
	if server == nil {
		own := destination
		if r.Destination != nil {
			if own, err = destinationOf(u, r.Application); err != nil {
				return p, err
			}
		}
		id := apiwrite.Int(own.Raw("server_id"))
		if server, err = models.Find[models.Server](u.Ctx, id); err == nil && server == nil {
			err = fmt.Errorf("no server with ID %d", id)
		}
		if err != nil {
			return p, err
		}
	}
	var project, environment string
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", r.Application.EnvironmentID).Scan(&project, &environment); err != nil {
		return p, err
	}
	return place{server.ID, server.Name, destination.ID(),
		"/project/" + project + "/environment/" + environment + "/application/" + r.Application.UUID + "/deployment/" + r.UUID}, nil
}

func destinationOf(u *apiwrite.Unit, app *models.Application) (*apiwrite.Record, error) {
	kind := apiwrite.Destination(phpvalue.OrEmpty(app.DestinationType)).Type
	found, err := u.List(kind, "id", "id=$1", app.DestinationID)
	if err == nil && len(found) == 0 {
		err = fmt.Errorf("no %s with ID %v", kind, phpvalue.Nullable(app.DestinationID))
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

// ErrDetached refuses a deployment to a server that was removed from the application.
var ErrDetached = errors.New("The server was removed from the application.")

// lockAttached needs the lock of the application. The removal of the server waits for its lock too, and then cancels the new
// deployment. The destination can have become the primary one.
func lockAttached(u *apiwrite.Unit, app, destination int64) error {
	var id int64
	err := u.Tx.QueryRowContext(u.Ctx, "SELECT id FROM additional_destinations WHERE application_id=$1 AND standalone_docker_id=$2 FOR UPDATE", app, destination).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	primary, err := models.Exists[models.Application](u.Ctx, "id=$1 AND destination_id=$2 AND destination_type=$3", app, destination, apiwrite.ModelOf("standalone_docker").Class)
	if err == nil && !primary {
		err = ErrDetached
	}
	return err
}

// lockApplicationAndServer locks stable rows, because an empty deployment queue
// has no row to lock. The order is the same everywhere.
func lockApplicationAndServer(u *apiwrite.Unit, app, server int64) error {
	var id int64
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT id FROM applications WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", app).Scan(&id); err != nil {
		return err
	}
	return u.Tx.QueryRowContext(u.Ctx, "SELECT id FROM servers WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", server).Scan(&id)
}

// admission applies the limits of the queue and finds duplicates.
func admission(u *apiwrite.Unit, r Request, commit string, server int64) (*Result, error) {
	var full bool
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT (SELECT count(*) FROM application_deployment_queues WHERE server_id=$1 AND status='queued')
 >=COALESCE((SELECT deployment_queue_limit FROM server_settings WHERE server_id=$1 ORDER BY id LIMIT 1),25)`, server).Scan(&full)
	if err != nil {
		return nil, err
	}
	if full {
		return &Result{Status: StatusFull, Message: "Deployment queue is full. Please wait for existing deployments to complete."}, nil
	}
	app := apiwrite.String(r.Application.ID)
	if r.RejectBusy {
		busy, err := models.Exists[models.ApplicationDeploymentQueue](u.Ctx, "application_id=$1 AND pull_request_id=$2 AND server_id=$3 AND status IN ('in_progress','queued')", app, r.PullRequest, server)
		if err != nil {
			return nil, err
		}
		if busy {
			return &Result{Status: StatusBusy, Message: "A deployment of this application is already queued or in progress on this server."}, nil
		}
	}
	if r.Force || r.Rollback || r.SkipLimits {
		return nil, nil
	}
	// A deployment with finished_at only cleans up, so it does not deploy this commit anymore.
	existing, err := models.Pluck[models.ApplicationDeploymentQueue, string](u.Ctx, "deployment_uuid", "id", `application_id=$1 AND commit=$2 AND pull_request_id=$3 AND docker_registry_image_tag IS NOT DISTINCT FROM $4
 AND (status='queued' OR status='in_progress' AND finished_at IS NULL)`, app, commit, r.PullRequest, r.ImageTag)
	if err != nil || len(existing) == 0 {
		return nil, err
	}
	return &Result{StatusSkipped, "Deployment already queued for this commit.", existing[0]}, nil
}

// Start starts a queued deployment when the limits allow it, or always with
// force (force_start_deployment). It reports false when the deployment waits, is
// not queued anymore, or could not be dispatched.
func Start(u *apiwrite.Unit, id int64, force bool) (bool, error) {
	if err := u.Commit(); err != nil {
		return false, err
	}
	var app string
	var server int64
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT application_id,COALESCE(server_id,-1) FROM application_deployment_queues WHERE id=$1", id).Scan(&app, &server); err != nil {
		return false, err
	}
	// Both rows can be in the trash. The deployment then stays in the queue.
	if err := lockApplicationAndServer(u, apiwrite.Int(app), server); err != nil && !(force && errors.Is(err, sql.ErrNoRows)) {
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return false, err
	}
	deployment, err := models.Load[models.ApplicationDeploymentQueue](u.Ctx, "id=$1", id)
	if err != nil || deployment == nil || deployment.Status != Queued {
		return false, err
	}
	changes := apiwrite.M()
	if !force {
		if ok, err := queuable(u, deployment, changes); err != nil || !ok {
			return false, err
		}
	}
	changes.Set("status", InProgress)
	if err := models.Update(u.Ctx, deployment, changes); err != nil {
		return false, err
	}
	started := &dispatch{}
	// PHP refuses such a commit when it creates the job.
	if _, invalid := GitRef(deployment.Commit, "deployment commit"); invalid != nil {
		if err := u.Commit(); err != nil {
			return false, err
		}
		_, err := Fail(u, id, "Deployment could not be started: "+invalid.Error())
		return false, err
	}
	started.after(u, deployment)
	err = u.Commit()
	return err == nil && started.err == nil, err
}

// Advance is queue_next_deployment(): it starts the queued deployments that can
// run now on the server of the application, on server (the one of the deployment
// that ended, or nil), and on every server where this application waits. A
// deployment that cannot start does not stop the others.
func Advance(u *apiwrite.Unit, app *models.Application, server *int64) error {
	var primary any
	servers := []int64{}
	destination, err := destinationOf(u, app)
	if err == nil {
		primary = destination.Raw("server_id")
		servers = append(servers, apiwrite.Int(primary))
	}
	if server != nil {
		servers = append(servers, *server)
	}
	// A build on a build server frees a slot that deployments on other servers of the team can wait for.
	team := int64(-1)
	if primary != nil {
		builders, err := BuildServers(u, app, apiwrite.Int(primary))
		if err != nil {
			return err
		}
		if len(builders) > 0 {
			if err := u.Tx.QueryRowContext(u.Ctx, "SELECT team_id FROM servers WHERE id=$1", primary).Scan(&team); err != nil {
				return err
			}
		}
	}
	return advance(u, `server_id=ANY($1) OR server_id IN (SELECT server_id FROM application_deployment_queues WHERE application_id=$2 AND status='queued')
 OR server_id IN (SELECT id FROM servers WHERE team_id=$3 AND deleted_at IS NULL)`, servers, apiwrite.String(app.ID), team)
}

// AdvanceAll starts the queued deployments of all servers that can run now.
func AdvanceAll(u *apiwrite.Unit) error { return advance(u, "true") }

func advance(u *apiwrite.Unit, where sqltext.SQL, args ...any) error {
	ids, err := models.Pluck[models.ApplicationDeploymentQueue, int64](u.Ctx, "id", "created_at,id", "status='queued' AND ("+where+")", args...)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := Start(u, id, false); err != nil {
			log.Print("cannot start a queued deployment")
			if err := u.Restart(); err != nil {
				return err
			}
		}
	}
	return u.Commit()
}

// Fail ends an in-progress deployment that no job runs, and starts the ones that
// it blocked. It reports false when the deployment is no longer in progress.
func Fail(u *apiwrite.Unit, id int64, reason string) (bool, error) {
	result, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_deployment_queues SET status='failed',finished_at=$2,updated_at=$2 WHERE id=$1 AND status='in_progress'", id, stamp(u.Now()))
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	deployment, err := models.Find[models.ApplicationDeploymentQueue](u.Ctx, id)
	if err == nil && deployment == nil {
		err = fmt.Errorf("no deployment with ID %d", id)
	}
	if err != nil {
		return false, err
	}
	if err := SyncGithub(u, deployment); err != nil {
		return false, err
	}
	line := strings.Repeat("=", 40)
	entries := LogOf(deployment)
	for _, text := range []string{line, reason, line} {
		if err := entries.Add(u, Entry{Text: text, Error: true}); err != nil {
			return false, err
		}
	}
	app, err := Application(u, deployment, false)
	if err != nil || app == nil {
		return true, err
	}
	if err := notifyFailure(u, app, deployment); err != nil {
		return true, err
	}
	if err := u.Commit(); err != nil {
		return true, err
	}
	return true, Advance(u, app, deployment.ServerID)
}

func notifyFailure(u *apiwrite.Unit, app *models.Application, deployment *models.ApplicationDeploymentQueue) error {
	if !apiwrite.Blank(phpvalue.OrEmpty(deployment.ParentDeploymentUUID)) {
		return nil
	}
	args := handoff.Args{"application": handoff.Model("Application", app.ID), "deployment_uuid": deployment.DeploymentUUID}
	if deployment.PullRequestID != 0 {
		previews, err := models.Pluck[models.ApplicationPreview, int64](u.Ctx, "id", "id", "application_id=$1 AND pull_request_id=$2", app.ID, deployment.PullRequestID)
		if err != nil || len(previews) == 0 {
			return err
		}
		args["preview"] = handoff.Model("ApplicationPreview", previews[0])
	}
	team, err := teamOf(u, app.EnvironmentID)
	if err != nil {
		return err
	}
	args["notifiable"] = handoff.Model("Team", team)
	u.AfterCommit(func(ctx context.Context) error {
		if u.Queue == nil || u.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\Application\DeploymentFailed`, Args: args}) != nil {
			log.Print("cannot queue the notification of a failed deployment")
		}
		return nil
	})
	return nil
}

func stamp(t time.Time) string { return t.Format("2006-01-02 15:04:05") }

var gitRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._\-/]*$`)

// GitRef is validateGitRef(). name is the text in the error, for example
// "rollback commit".
func GitRef(input, name string) (string, error) {
	input = phpvalue.Trim(input)
	switch {
	case input == "" || input == "HEAD" || gitRef.MatchString(input):
		return input, nil
	case strings.HasPrefix(input, "-"):
		return "", fmt.Errorf("Invalid %s: must not start with a hyphen.", name)
	}
	return "", fmt.Errorf("Invalid %s: contains disallowed characters. Only alphanumeric characters, dots, hyphens, underscores, and slashes are allowed.", name)
}
