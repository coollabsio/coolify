package misc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serversetup"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

func init() {
	live.Register("ProvisionGithubRunnerJob", provisionRunnerJob, live.Options{Timeout: 15 * time.Minute})
	live.Register("CleanupGithubRunnerJob", cleanupRunnerJob, live.Options{Timeout: 2 * time.Minute})
	live.Register("DeregisterGithubRunnerJob", deregisterRunnerJob, live.Options{Tries: deregisterTries, Timeout: 2 * time.Minute})
	live.Register("ReconcileGithubRunnersJob", reconcileRunnersJob, live.Options{Timeout: 5 * time.Minute, Unique: &live.Unique{For: 5 * time.Minute, ID: reconcileID}})
}

const (
	deregisterTries      = 5
	deregisterDelay      = time.Minute
	provisionAttempts    = 3
	provisionRetryDelay  = 30 * time.Second
	provisioningTimeout  = 20 // minutes
	defaultCapacityWait  = 60 // minutes
	reconcileListTimeout = 30 * time.Second
	reconcileCleanupTime = time.Minute // For all orphaned runners of one run. The next run removes the others.

	// occupying are the states in which an execution has a runner on its server.
	occupying = "status IN ('provisioning','idle','running')"
)

// runnerExecution is a row of github_runner_executions.
type runnerExecution struct {
	id, app          int64
	uuid, status     string
	config, server   sql.NullInt64
	runner, job      sql.NullInt64
	started          bool
	repository       string
	labels           []string
	isPullRequest    bool
	attempts         int64
	ready, startedAt sql.NullTime
	updated          time.Time
}

func (e *runnerExecution) active() bool {
	return slices.Contains([]string{"queued", "provisioning", "idle", "running"}, e.status)
}

func texts(raw []byte) (out []string) {
	value, _ := apiwrite.Decode(raw)
	switch list := value.(type) {
	case []any:
		for _, item := range list {
			out = append(out, apiwrite.String(item))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			out = append(out, apiwrite.String(list.Get(key)))
		}
	}
	return out
}

func loadExecutions(ctx context.Context, db apiwrite.Querier, where sqltext.SQL, args ...any) ([]*runnerExecution, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, github_app_id, uuid, status, github_runner_config_id, server_id, runner_id, workflow_job_id, started_at IS NOT NULL,
 coalesce(repository_full_name, ''), labels, coalesce(is_pull_request, false), provision_attempts, ready_at, started_at, coalesce(updated_at, 'epoch') FROM github_runner_executions WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*runnerExecution
	for rows.Next() {
		e := &runnerExecution{}
		var labels []byte
		if err := rows.Scan(&e.id, &e.app, &e.uuid, &e.status, &e.config, &e.server, &e.runner, &e.job, &e.started, &e.repository, &labels,
			&e.isPullRequest, &e.attempts, &e.ready, &e.startedAt, &e.updated); err != nil {
			return nil, err
		}
		e.labels = texts(labels)
		out = append(out, e)
	}
	return out, rows.Err()
}

func loadExecution(ctx context.Context, d *live.Deps, id int64) (*runnerExecution, error) {
	found, err := loadExecutions(ctx, d.DB, "id=$1", id)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func loadRunnerConfigs(ctx context.Context, db apiwrite.Querier, where sqltext.SQL, args ...any) ([]*runnerConfig, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, server_id, labels, allow_pull_requests, max_runners, docker_mode, coalesce(runner_image, ''), coalesce(cpu_limit, ''), coalesce(memory_limit, ''), (SELECT server_metadata FROM servers WHERE servers.id=github_runner_configs.server_id AND deleted_at IS NULL)
 FROM github_runner_configs WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*runnerConfig
	for rows.Next() {
		c := &runnerConfig{}
		var labels, metadata []byte
		if err := rows.Scan(&c.id, &c.server, &labels, &c.allowPullRequests, &c.maxRunners, &c.dockerMode, &c.image, &c.cpu, &c.memory, &metadata); err != nil {
			return nil, err
		}
		saved := models.JSON(metadata)
		c.architecture = models.RunnerArchitecture(&saved)
		c.labels = texts(labels)
		if strings.TrimSpace(c.image) == "" {
			c.image = cmp.Or(config.Get().Images.Runner, "ghcr.io/actions/actions-runner:latest")
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func pushRunnerJob(ctx context.Context, d *live.Deps, class string, delay time.Duration, args handoff.Args) error {
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\` + class, Args: args, Delay: delay})
}

// provisionQueued starts the oldest queued executions of a GitHub App.
func provisionQueued(ctx context.Context, d *live.Deps, app int64) error {
	ids, err := models.Pluck[models.GithubRunnerExecution, int64](d.Write.Context(ctx), "id", "id LIMIT 10", "github_app_id=$1 AND status='queued'", app)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := pushRunnerJob(ctx, d, "ProvisionGithubRunnerJob", 0, handoff.Args{"executionId": id}); err != nil {
			return err
		}
	}
	return nil
}

func queueRunnerCleanup(ctx context.Context, d *live.Deps, id int64) error {
	return pushRunnerJob(ctx, d, "CleanupGithubRunnerJob", 0, handoff.Args{"executionId": id})
}

// finishExecution marks a runner as finished. It keeps the first completion time.
func finishExecution(ctx context.Context, d *live.Deps, id int64, status, message string) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE github_runner_executions SET status=$2, error_message=$3, completed_at=coalesce(completed_at, $4::timestamp), updated_at=$4::timestamp WHERE id=$1`,
		id, status, message, stamp(d))
	return err
}

// provisionRunnerJob starts a runner for one job on the least busy server that matches. Without free capacity the
// execution stays queued, and CleanupGithubRunnerJob or ReconcileGithubRunnersJob tries again.
func provisionRunnerJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ ExecutionID int64 }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	execution, config, err := reserveRunner(ctx, d, args.ExecutionID)
	if err != nil || execution == nil {
		return err
	}
	if err := startRunner(ctx, d, execution, config); err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // ReconcileGithubRunnersJob ends the execution.
		}
		return retryRunner(ctx, d, execution, err)
	}
	return nil
}

// reserveRunner moves the execution to a server. The row locks stop parallel jobs from giving a server too many runners.
func reserveRunner(ctx context.Context, d *live.Deps, id int64) (execution *runnerExecution, config *runnerConfig, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := loadExecutions(ctx, u.Tx, "id=$1 FOR UPDATE", id)
		if err != nil || len(found) == 0 || found[0].status != "queued" {
			return err
		}
		wanted := found[0]
		configs, err := loadRunnerConfigs(ctx, u.Tx, `github_app_id=$1 AND is_enabled ORDER BY id FOR UPDATE`, wanted.app)
		if err != nil {
			return err
		}
		least := int64(0)
		for _, c := range configs {
			server, err := stopping.LoadServer(ctx, d.DB, c.server, false)
			if err != nil {
				return err
			}
			if server == nil || !c.matches(wanted.labels) || wanted.isPullRequest && !c.allowPullRequests || server.Role == "deployment" ||
				server.IP == "host.docker.internal" || server.ID == 0 || !d.ServerEnv().Functional(server.Server) {
				continue
			}
			count, err := models.Count[models.GithubRunnerExecution](u.Ctx, "github_runner_config_id=$1 AND "+occupying, c.id)
			if err != nil {
				return err
			}
			occupied := int64(count)
			if occupied < c.maxRunners && (config == nil || occupied < least) {
				config, least = c, occupied
			}
		}
		if config == nil {
			return nil
		}
		execution = wanted
		execution.status = "provisioning"
		execution.attempts++
		execution.config, execution.server = sql.NullInt64{Int64: config.id, Valid: true}, sql.NullInt64{Int64: config.server, Valid: true}
		_, err = u.Tx.ExecContext(ctx, `UPDATE github_runner_executions SET github_runner_config_id=$2, server_id=$3, status='provisioning', runner_name=$4, provision_attempts=$5, updated_at=$6::timestamp WHERE id=$1`,
			id, config.id, config.server, runnerName(execution.uuid), execution.attempts, stamp(d))
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return execution, config, nil
}

func startRunner(ctx context.Context, d *live.Deps, execution *runnerExecution, config *runnerConfig) error {
	server, err := stopping.LoadServer(ctx, d.DB, config.server, false)
	if err != nil {
		return err
	}
	if server == nil {
		return errors.New("The server of the runner no longer exists.")
	}
	api, err := newRunnerAPI(ctx, d, execution.app)
	if err != nil {
		return err
	}
	group, err := runnerGroup(ctx, d, execution.app)
	if err != nil {
		return err
	}
	if group == 0 {
		if group, err = api.createGroup(ctx); err != nil {
			return err
		}
	}
	container := &runnerContainer{uuid: execution.uuid, config: config, server: server}
	if _, err := d.Remote.Run(ctx, server.Server.Server, container.prepare(), remote.Opts{Timeout: 15 * time.Minute}); err != nil {
		return err
	}
	if container.usesDind() {
		if err := waitForDocker(ctx, d, container); err != nil {
			return err
		}
	}
	if stopped, err := stopIfFinished(ctx, d, execution); err != nil || stopped {
		return err
	}
	runner, registration, err := api.register(ctx, runnerName(execution.uuid), config.registeredLabels(), group)
	if err != nil {
		return err
	}
	if _, err := d.DB.ExecContext(ctx, `UPDATE github_runner_executions SET runner_id=$2, updated_at=$3::timestamp WHERE id=$1`, execution.id, runner, stamp(d)); err != nil {
		return err
	}
	execution.runner = sql.NullInt64{Int64: runner, Valid: true}
	// The check also reads the server again, so a transfer that just finished stops the start.
	if stopped, err := stopIfFinished(ctx, d, execution); err != nil || stopped {
		return err
	}
	if _, err := run(ctx, d, server, false, container.start(registration)...); err != nil {
		return err
	}
	if stopped, err := stopIfFinished(ctx, d, execution); err != nil || stopped {
		return err
	}
	_, err = d.DB.ExecContext(ctx, `UPDATE github_runner_executions SET ready_at=$2::timestamp, updated_at=$2::timestamp, status=CASE status WHEN 'provisioning' THEN 'idle' ELSE status END WHERE id=$1 AND `+occupying,
		execution.id, stamp(d))
	return err
}

func waitForDocker(ctx context.Context, d *live.Deps, c *runnerContainer) error {
	for range 60 {
		if version, err := run(ctx, d, c.server, true, c.dockerReady()); err != nil || strings.TrimSpace(version) != "" {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("The Docker sidecar did not start within 60 seconds.")
}

// stopIfFinished stops the start of a runner whose execution ended, or whose server went to another instance, meanwhile.
func stopIfFinished(ctx context.Context, d *live.Deps, execution *runnerExecution) (bool, error) {
	current, err := loadExecution(ctx, d, execution.id)
	if err != nil {
		return false, err
	}
	if current == nil {
		// The execution is deleted together with its server.
		if execution.runner.Int64 == 0 {
			return true, nil
		}
		return true, pushRunnerJob(ctx, d, "DeregisterGithubRunnerJob", 0, handoff.Args{"githubAppId": execution.app, "runnerId": execution.runner.Int64})
	}
	*execution = *current
	transferred := false
	if execution.server.Valid {
		server, err := stopping.LoadServer(ctx, d.DB, execution.server.Int64, false)
		if err != nil {
			return false, err
		}
		transferred = server != nil && server.IsTransferredAway()
	}
	if execution.active() && !transferred {
		return false, nil
	}
	if execution.active() {
		if err := finishExecution(ctx, d, execution.id, "cancelled", "The server was transferred to another Coolify instance."); err != nil {
			return true, err
		}
	}
	return true, queueRunnerCleanup(ctx, d, execution.id)
}

// retryRunner removes a runner that did not start and queues its job again, or marks it failed after the last attempt.
// GitHub keeps the job queued, so a later runner with matching labels can still take it.
func retryRunner(ctx context.Context, d *live.Deps, execution *runnerExecution, cause error) error {
	if stopped, err := stopIfFinished(ctx, d, execution); err != nil || stopped {
		return err
	}
	attempt, reason := execution.attempts, cause.Error()
	if attempt >= provisionAttempts {
		if _, err := d.DB.ExecContext(ctx, `UPDATE github_runner_executions SET status='failed', error_message=$2, completed_at=$3::timestamp, updated_at=$3::timestamp WHERE id=$1 AND status='provisioning'`,
			execution.id, remote.Redact(fmt.Sprintf("Could not start a runner after %d attempts: %s", attempt, reason), nil, nil), stamp(d)); err != nil {
			return err
		}
		return queueRunnerCleanup(ctx, d, execution.id)
	}
	// The next attempt has the same names, so the Docker resources must be gone.
	if err := cleanupRunner(ctx, d, execution.id); err != nil {
		return err
	}
	result, err := d.DB.ExecContext(ctx, `UPDATE github_runner_executions SET status='queued', github_runner_config_id=NULL, server_id=NULL, runner_name=NULL, runner_id=NULL, ready_at=NULL,
 error_message=$2, updated_at=$3::timestamp WHERE id=$1 AND status='provisioning'`,
		execution.id, remote.Redact(fmt.Sprintf("Attempt %d of %d failed: %s", attempt, provisionAttempts, reason), nil, nil), stamp(d))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	return pushRunnerJob(ctx, d, "ProvisionGithubRunnerJob", provisionRetryDelay*time.Duration(attempt), handoff.Args{"executionId": execution.id})
}

func cleanupRunnerJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ ExecutionID int64 }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return cleanupRunner(ctx, d, args.ExecutionID)
}

// cleanupRunner removes the Docker resources of a finished runner, cancels the workflow run of a job that it did not
// finish, removes the runner from GitHub, and gives the free capacity to the next execution.
func cleanupRunner(ctx context.Context, d *live.Deps, id int64) error {
	execution, err := loadExecution(ctx, d, id)
	if err != nil || execution == nil {
		return err
	}
	var server *stopping.Server
	if execution.server.Valid {
		if server, err = stopping.LoadServer(ctx, d.DB, execution.server.Int64, false); err != nil {
			return err
		}
	}
	// Another Coolify instance manages a transferred server and its runners.
	if server != nil && server.IsTransferredAway() {
		return provisionQueued(ctx, d, execution.app)
	}
	if server != nil {
		if _, err := run(ctx, d, server, true, runnerCleanup(execution.uuid)...); err != nil {
			return err
		}
	}
	api, err := newRunnerAPI(ctx, d, execution.app)
	if err != nil {
		return err
	}
	// A job without a result stays in progress at GitHub after its runner is gone.
	if execution.status != "completed" && execution.started && execution.job.Valid && strings.TrimSpace(execution.repository) != "" {
		if err := api.cancelRun(ctx, execution.repository, execution.job.Int64); err != nil {
			warn("cannot cancel the workflow run of runner %d", id)
		}
	}
	if execution.runner.Int64 != 0 {
		if err := api.remove(ctx, execution.runner.Int64); err != nil {
			// GitHub refuses to remove a runner that has a job, for example until a cancelled run ends.
			if err := pushRunnerJob(ctx, d, "DeregisterGithubRunnerJob", deregisterDelay, handoff.Args{"githubAppId": execution.app, "runnerId": execution.runner.Int64}); err != nil {
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return provisionQueued(ctx, d, execution.app)
}

func deregisterRunnerJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ GithubAppID, RunnerID int64 }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	api, err := newRunnerAPI(ctx, d, args.GithubAppID)
	if gitsource.ErrNotFound(err) {
		return nil
	}
	if err == nil {
		err = api.remove(ctx, args.RunnerID)
	}
	if err == nil {
		return nil
	}
	if attempt := live.Attempt(ctx); attempt < deregisterTries {
		return live.Release(deregisterDelay * time.Duration(attempt))
	}
	warn("cannot remove runner %d of GitHub App %d", args.RunnerID, args.GithubAppID)
	return nil
}

type reconcileArgs struct{ ServerID *int64 }

func reconcileID(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args reconcileArgs
	err := json.Unmarshal(raw, &args)
	if args.ServerID == nil {
		return "", err
	}
	return itoa(*args.ServerID), err
}

// reconcileRunnersJob compares the executions with the containers on one server. Without a server it queues one job for
// each runner server, so a server that does not answer delays only its own runners.
func reconcileRunnersJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args reconcileArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if args.ServerID != nil {
		server, err := stopping.LoadServer(ctx, d.DB, *args.ServerID, false)
		if err != nil || server == nil || !d.ServerEnv().Functional(server.Server) {
			return err
		}
		return reconcileServer(ctx, d, server)
	}
	servers, err := apiwrite.Column[int64](ctx, d.DB, `SELECT id FROM servers WHERE deleted_at IS NULL AND id IN (SELECT server_id FROM github_runner_configs WHERE is_enabled
 UNION SELECT server_id FROM github_runner_executions WHERE `+occupying+`) ORDER BY id`)
	if err != nil {
		return err
	}
	for _, id := range servers {
		server, err := stopping.LoadServer(ctx, d.DB, id, false)
		if err != nil {
			return err
		}
		if server != nil && d.ServerEnv().Functional(server.Server) {
			if err := pushRunnerJob(ctx, d, "ReconcileGithubRunnersJob", 0, handoff.Args{"serverId": id}); err != nil {
				return err
			}
		}
	}
	// The executions of a server that is gone block the deletion of the GitHub App.
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := deregisterRunners(u, `server_id IS NULL`); err != nil {
			return err
		}
		_, err := u.Tx.ExecContext(ctx, `DELETE FROM github_runner_executions WHERE server_id IS NULL AND `+occupying)
		return err
	})
	if err != nil {
		return err
	}
	return reconcileQueued(ctx, d)
}

var runnerUUID = regexp.MustCompile(`^[a-z0-9]+$`)

func reconcileServer(ctx context.Context, d *live.Deps, s *stopping.Server) error {
	// One attempt, because the job runs again in a minute.
	out, err := d.Remote.Run(ctx, s.Server.Server, []string{runnerList}, remote.Opts{IgnoreErrors: true, Timeout: reconcileListTimeout, MaxAttempts: 1})
	if err != nil || out.Null {
		return err
	}
	var order []string
	states := map[string]map[string]string{} // By the uuid of the execution and the name of the container.
	foreign := map[string]bool{}             // Another Coolify instance on the same host started these.
	for line := range strings.Lines(out.Text) {
		fields := strings.Fields(line)
		if len(fields) != 3 && len(fields) != 4 || !runnerUUID.MatchString(fields[0]) {
			continue
		}
		uuid := fields[0]
		if states[uuid] == nil {
			states[uuid] = map[string]string{}
			order = append(order, uuid)
		}
		states[uuid][fields[1]] = fields[2]
		if len(fields) == 4 && fields[3] != s.UUID {
			foreign[uuid] = true
		}
	}
	executions, err := loadExecutions(ctx, d.DB, `server_id=$1 AND `+occupying+` ORDER BY id`, s.ID)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, e := range executions {
		known[e.uuid] = true
		status, message, err := runnerFailure(ctx, d, e, states[e.uuid][runnerName(e.uuid)])
		if err != nil {
			return err
		}
		if status == "" {
			continue
		}
		if err := finishExecution(ctx, d, e.id, status, message); err != nil {
			return err
		}
		if err := queueRunnerCleanup(ctx, d, e.id); err != nil {
			return err
		}
	}
	orphans := slices.DeleteFunc(order, func(uuid string) bool { return known[uuid] || foreign[uuid] })
	// One host can be more than one server in Coolify, so the list also has the runners of the others.
	occupied, err := models.Pluck[models.GithubRunnerExecution, string](d.Write.Context(ctx), "uuid", "", "uuid=ANY($1) AND "+occupying, append([]string{}, orphans...))
	if err != nil {
		return err
	}
	deadline := d.Now().Add(reconcileCleanupTime)
	for _, uuid := range orphans {
		if slices.Contains(occupied, uuid) {
			continue
		}
		left := deadline.Sub(d.Now()).Truncate(time.Second)
		if left < time.Second {
			break
		}
		if _, err := d.Remote.Run(ctx, s.Server.Server, runnerCleanup(uuid), remote.Opts{IgnoreErrors: true, Timeout: left, MaxAttempts: 1}); err != nil {
			return err
		}
	}
	row, err := models.Find[models.Server](d.Write.Context(ctx), s.ID)
	if err != nil || row == nil {
		return err
	}
	metadata, _ := row.ServerMetadata.Decode().(*apiwrite.Map)
	if arch := apiwrite.String(metadata.Get("arch")); arch == "" || arch == "Unknown" {
		return (serversetup.Setup{Env: d.ServerEnv(), Server: s.Server}).SaveMetadata(ctx)
	}
	return nil
}

// runnerFailure tells why a runner must end. state is the state of its container. An empty status means that it goes on.
func runnerFailure(ctx context.Context, d *live.Deps, e *runnerExecution, state string) (status, message string, err error) {
	before := func(at time.Time, minutes int64) bool {
		return at.Before(d.Now().Add(-time.Duration(minutes) * time.Minute))
	}
	if e.status == "provisioning" {
		if before(e.updated, provisioningTimeout) {
			return "failed", "Provisioning did not finish in " + strconv.Itoa(provisioningTimeout) + " minutes.", nil
		}
		return "", "", nil
	}
	if !slices.Contains([]string{"running", "restarting", "paused"}, state) {
		return "failed", "The runner container stopped before GitHub reported a job result.", nil
	}
	if !e.config.Valid {
		return "", "", nil
	}
	config, err := models.Find[models.GithubRunnerConfig](d.Write.Context(ctx), e.config.Int64)
	if err != nil || config == nil {
		return "", "", err
	}
	since := func(at sql.NullTime) time.Time {
		if at.Valid {
			return at.Time
		}
		return e.updated
	}
	switch {
	case e.status == "idle" && before(since(e.ready), config.IdleTimeout):
		return "cancelled", fmt.Sprintf("No job was assigned to the runner within %d minutes.", config.IdleTimeout), nil
	case e.status == "running" && before(since(e.startedAt), config.JobTimeout):
		return "timed_out", fmt.Sprintf("The job ran longer than %d minutes.", config.JobTimeout), nil
	}
	return "", "", nil
}

// reconcileQueued ends the executions that waited too long for a server, and starts the others. A disabled configuration
// also counts, because it only pauses the queue.
func reconcileQueued(ctx context.Context, d *live.Deps) error {
	apps, err := apiwrite.Column[int64](ctx, d.DB, `SELECT github_app_id FROM github_runner_executions WHERE status='queued' GROUP BY github_app_id ORDER BY min(id)`)
	if err != nil {
		return err
	}
	for _, app := range apps {
		wait, err := apiwrite.Column[int64](ctx, d.DB, `SELECT coalesce(max(capacity_wait_timeout), $2::bigint) FROM github_runner_configs WHERE github_app_id=$1`, app, defaultCapacityWait)
		if err != nil {
			return err
		}
		late, err := models.Pluck[models.GithubRunnerExecution, int64](d.Write.Context(ctx), "id", "id", "status='queued' AND github_app_id=$1 AND coalesce(queued_at, created_at)<$2::timestamp", app, d.Now().Add(-time.Duration(wait[0])*time.Minute).UTC().Format(time.DateTime))
		if err != nil {
			return err
		}
		for _, id := range late {
			if err := finishExecution(ctx, d, id, "timed_out", fmt.Sprintf("No runner server had free capacity within %d minutes.", wait[0])); err != nil {
				return err
			}
		}
		if err := provisionQueued(ctx, d, app); err != nil {
			return err
		}
	}
	return nil
}
