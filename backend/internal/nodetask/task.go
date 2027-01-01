// Package nodetask runs the scheduled tasks of cluster workloads on their Nodes through Sentinel.
package nodetask

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/schedule"
	"app/internal/throttle"
	"app/models"
)

const (
	taskOutputLimit        = 1024 * 1024
	taskDisableAfterRuns   = 10
	taskDisableAfter       = 24 * time.Hour
	taskFailedNotification = `App\Notifications\ScheduledTask\TaskFailed`
)

type taskRecord struct {
	id         int64
	uuid       string
	name       string
	command    string
	enabled    bool
	shell      bool
	timeout    int64
	teamID     int64
	workloadID *int64
	occurrence *string
}

type taskArgs struct {
	Task           handoff.ModelRef `json:"task"`
	OccurrenceUUID *string          `json:"occurrenceUuid"`
}

// RunIfWorkload runs a ScheduledTaskJob for a task of a NodeWorkload. handled is false for a task of an application or a service.
func RunIfWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage) (handled bool, err error) {
	task, err := taskLoad(ctx, d, raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if task.workloadID == nil {
		return false, nil
	}
	return true, task.runJob(ctx, d)
}

// FailedIfWorkload is failed() for a task of a NodeWorkload. handled is false for a task of an application or a service.
func FailedIfWorkload(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) (handled bool, err error) {
	task, err := taskLoad(ctx, d, raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if task.workloadID == nil {
		return false, nil
	}
	return true, task.failed(ctx, d, cause)
}

func taskLoad(ctx context.Context, d *live.Deps, raw json.RawMessage) (*taskRecord, error) {
	var args taskArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	task := &taskRecord{occurrence: args.OccurrenceUUID}
	var workload sql.NullInt64
	err := d.DB.QueryRowContext(ctx, `SELECT id, uuid, name, command, enabled, COALESCE(use_shell, true), COALESCE(timeout, 300), team_id, node_workload_id
		FROM scheduled_tasks WHERE id=$1`, args.Task.ID).
		Scan(&task.id, &task.uuid, &task.name, &task.command, &task.enabled, &task.shell, &task.timeout, &task.teamID, &workload)
	if err != nil {
		return nil, err
	}
	if workload.Valid {
		value := workload.Int64
		task.workloadID = &value
	}
	return task, nil
}

// RunningContainer is RunNodeWorkloadCommand::runningContainers($workload)->first(): the first running
// container of a workload on a Node of its team, or nil when no container runs.
func RunningContainer(ctx context.Context, workload *models.NodeWorkload) (*models.Node, string, error) {
	type container struct {
		Name   string `db:"name"`
		NodeID int64  `db:"node_id"`
	}
	rows, err := models.Select[container](ctx, `SELECT c.name, c.node_id FROM node_containers c JOIN nodes n ON n.id=c.node_id
		WHERE c.node_workload_id=$1 AND c.state='running' AND c.name LIKE $2 AND n.team_id=$3
		ORDER BY c.node_id, c.runtime_created_at DESC NULLS LAST, c.id LIMIT 1`,
		workload.ID, "coolify-"+workload.UUID+"-%", workload.TeamID)
	if err != nil || len(rows) == 0 {
		return nil, "", err
	}
	node, err := models.FirstOwned[models.Node](ctx, workload.TeamID, "", "id=$2", rows[0].NodeID)
	if err != nil || node == nil {
		return nil, "", err
	}
	return node, rows[0].Name, nil
}

type taskRun struct {
	task      *taskRecord
	d         *live.Deps
	started   time.Time
	redact    taskRedactor
	team      *int64
	execution int64
	gone      bool // The task was deleted and its execution row went with it.
}

func (t *taskRecord) runJob(ctx context.Context, d *live.Deps) error {
	if live.Attempt(ctx) > 1 {
		return live.Fail(errors.New("The worker stopped while this task was running. The task is not run again late."))
	}
	deliveries := schedule.Deliveries{Deps: d}
	if t.occurrence != nil && !t.enabled {
		return deliveries.Skip(ctx, *t.occurrence)
	}
	redact := taskNewRedactor(ctx, d, t.workloadID)
	if t.occurrence != nil {
		claimed, err := deliveries.Claim(ctx, *t.occurrence, live.ID(ctx))
		if err != nil || !claimed {
			return err
		}
	}
	run := &taskRun{task: t, d: d, started: d.Now(), redact: redact}
	finishGone := func() error {
		if t.occurrence != nil {
			return deliveries.Complete(ctx, *t.occurrence, live.ID(ctx))
		}
		return nil
	}
	err := run.run(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if run.gone {
		return finishGone()
	}
	if err != nil {
		err = errors.New(redact(err.Error()))
		if updateErr := run.update(ctx, apiwrite.M("status", "failed", "message", err.Error())); updateErr != nil {
			return updateErr
		}
		if run.gone {
			return finishGone()
		}
	} else if t.occurrence != nil {
		if completeErr := deliveries.Complete(ctx, *t.occurrence, live.ID(ctx)); completeErr != nil {
			return completeErr
		}
	}
	if run.team != nil {
		if eventErr := taskEvent(ctx, d, "ScheduledTaskDone", *run.team); eventErr != nil {
			return eventErr
		}
	}
	finished := d.Now()
	seconds := phpvalue.Round(finished.Sub(run.started).Seconds(), 2)
	return errors.Join(err, run.update(ctx, apiwrite.M("finished_at", phptime.DateTime(finished), "duration", seconds)))
}

func (r *taskRun) update(ctx context.Context, values *apiwrite.Map) error {
	if r.execution == 0 {
		return nil
	}
	updated, err := taskUpdateRow[models.ScheduledTaskExecution](ctx, r.d, r.execution, values)
	if err == nil && !updated {
		r.gone = true
	}
	return err
}

func taskUpdateRow[T models.Model](ctx context.Context, d *live.Deps, id int64, values *apiwrite.Map) (bool, error) {
	updated := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[T](u.Ctx, "id=$1", id)
		if err != nil || row == nil {
			return err
		}
		updated = true
		return models.Update(u.Ctx, row, values)
	})
	return updated, err
}

func (r *taskRun) run(ctx context.Context) error {
	if r.task.workloadID == nil {
		return errors.New("ScheduledTaskJob failed: No resource found.")
	}
	team, err := taskFindTeam(ctx, r.d.DB, r.task.teamID)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf(`No query results for model [App\Models\Team] %d`, r.task.teamID)
	}
	r.team = team
	workload, err := models.First[models.NodeWorkload](r.d.Write.Context(ctx), "", "id=$1", *r.task.workloadID)
	if err != nil {
		return err
	}
	if workload == nil {
		return errors.New("ScheduledTaskJob failed: No resource found.")
	}
	missing := false
	if err := r.d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		// The task can be deleted between the start of the job and this insert. Lock it, so that the delete waits for
		// this row, and create no row for a task that is gone.
		task, err := models.Lock[models.ScheduledTask](u.Ctx, r.task.id)
		if err != nil {
			return err
		}
		if task == nil {
			missing = true
			return nil
		}
		execution, err := models.Create[models.ScheduledTaskExecution](u.Ctx, apiwrite.M(
			"uuid", taskExecutionID(ctx, 24), "scheduled_task_id", r.task.id,
			"started_at", phptime.DateTime(r.started), "retry_count", int64(live.Attempt(ctx)-1)))
		if err == nil {
			r.execution = execution.ID
		}
		return err
	}); err != nil {
		return err
	}
	if missing {
		return nil
	}
	if taskEvent(ctx, r.d, "ScheduledTaskDone", *team) != nil {
		log.Print("nodetask: cannot tell the browser about a new task execution")
	}
	node, container, err := RunningContainer(r.d.Write.Context(ctx), workload)
	if err != nil {
		return err
	}
	if node == nil {
		return r.update(ctx, apiwrite.M("status", "skipped", "message", "Skipped: the resource has no running container."))
	}
	argv, err := taskCommandArguments(r.task.command, r.task.shell)
	if err != nil {
		return err
	}
	result, err := taskRunCommand(ctx, r.d, node, container, argv, time.Duration(r.task.timeout)*time.Second)
	if err != nil {
		return err
	}
	raw := string(result.output)
	if result.truncated {
		raw += "\n\n[... Output truncated at 1MB limit ...]"
	}
	text := r.redact(raw)
	if result.exitCode != nil && *result.exitCode == 0 && !result.timedOut {
		if err := r.update(ctx, apiwrite.M("status", "success", "message", text)); err != nil {
			return err
		}
		if r.gone {
			return nil
		}
		if err := taskNotify(ctx, r.d, r.team, `ScheduledTask\TaskSuccess`, handoff.Args{
			"task": handoff.Model("ScheduledTask", r.task.id), "output": text,
		}); err != nil {
			return err
		}
		recovered, err := r.recordSuccess(ctx)
		if err != nil || !recovered {
			return err
		}
		url, err := taskURL(ctx, r.d, workload, r.task.uuid)
		if err != nil {
			return err
		}
		return taskNotify(ctx, r.d, r.team, "ScheduledJobRecovered", handoff.Args{
			"failureEvent": "scheduled_task_failure", "title": "Scheduled task (" + r.task.name + ") works again.",
			"webhookEvent": "task_recovered", "url": url,
			"webhookData": map[string]string{"task_name": r.task.name, "task_uuid": r.task.uuid},
			"resource":    handoff.Model("NodeWorkload", workload.ID),
		})
	}
	var reason string
	if result.timedOut || result.exitCode == nil {
		reason = result.runError
		if reason == "" {
			reason = "The command did not finish."
		}
	} else {
		reason = fmt.Sprintf("The command exited with code %d.", *result.exitCode)
	}
	return errors.New(r.redact(strings.TrimSpace(reason + "\n" + text)))
}

func (r *taskRun) recordSuccess(ctx context.Context) (bool, error) {
	if _, err := r.d.DB.ExecContext(ctx, `UPDATE scheduled_tasks SET consecutive_failures = 0, failing_since = NULL, updated_at = $2
		WHERE id = $1 AND (consecutive_failures > 0 OR failing_since IS NOT NULL)`, r.task.id, phptime.DateTime(r.d.Now())); err != nil {
		return false, err
	}
	return throttle.Release(ctx, r.d.DB, throttle.Subject{Model: "ScheduledTask", ID: r.task.id}, taskFailedNotification)
}

func (r *taskRecord) failed(ctx context.Context, d *live.Deps, cause error) error {
	if r.occurrence != nil {
		if err := (schedule.Deliveries{Deps: d}).Fail(ctx, *r.occurrence, live.ID(ctx)); err != nil {
			return err
		}
	}
	if taskMovedToOtherNode(ctx, d, "scheduled_task", r.id) {
		return nil
	}
	var exists bool
	if err := d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM scheduled_tasks WHERE id=$1)`, r.id).Scan(&exists); err != nil || !exists {
		return err
	}
	redact := taskNewRedactor(ctx, d, r.workloadID)
	message := redact(taskReason(cause))
	failMessage := fmt.Sprintf("Job permanently failed after %d attempts", live.Attempt(ctx))
	if cause != nil {
		failMessage += ": " + message
	}
	if _, err := d.DB.ExecContext(ctx, `UPDATE scheduled_task_executions SET status = 'failed', message = $2, error_details = '', finished_at = $3::timestamp, updated_at = $3::timestamp
		WHERE uuid = $1 AND finished_at IS NULL`, taskExecutionID(ctx, 24), failMessage, phptime.DateTime(d.Now())); err != nil {
		return err
	}
	disabled, err := r.recordFailure(ctx, d)
	if err != nil {
		log.Printf("nodetask: cannot record the failure of task %s", r.uuid)
	}
	team, err := taskFindTeam(ctx, d.DB, r.teamID)
	if err != nil {
		return err
	}
	return taskNotify(ctx, d, team, `ScheduledTask\TaskFailed`, handoff.Args{
		"task": handoff.Model("ScheduledTask", r.id), "output": message, "disabled": disabled,
	})
}

func (t *taskRecord) recordFailure(ctx context.Context, d *live.Deps) (disabled bool, err error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var failures int64
	var since time.Time
	var enabled bool
	now := d.Now().UTC().Truncate(time.Second)
	if err := tx.QueryRowContext(ctx, `UPDATE scheduled_tasks SET consecutive_failures = consecutive_failures + 1, failing_since = COALESCE(failing_since, $2::timestamp), updated_at = $2::timestamp
		WHERE id = $1 RETURNING consecutive_failures, failing_since, enabled`, t.id, phptime.DateTime(now)).Scan(&failures, &since, &enabled); err != nil {
		return false, err
	}
	if enabled && failures >= taskDisableAfterRuns && !since.After(now.Add(-taskDisableAfter)) {
		disabled = true
		if _, err := tx.ExecContext(ctx, `UPDATE scheduled_tasks SET enabled = false, disabled_reason = $2, updated_at = $3 WHERE id = $1`, t.id,
			fmt.Sprintf("Disabled automatically after %d failed runs in a row since %s UTC.", failures, phptime.DateTime(since)), phptime.DateTime(d.Now())); err != nil {
			return false, err
		}
	}
	return disabled, tx.Commit()
}

func taskReason(err error) string {
	if err == nil {
		return "Unknown error"
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok && len(joined.Unwrap()) > 0 {
		err = joined.Unwrap()[0]
	}
	return err.Error()
}

func taskExecutionID(ctx context.Context, length int) string {
	sum := sha256.Sum256([]byte("execution:" + live.ID(ctx)))
	text := new(big.Int).SetBytes(sum[:]).Text(36)
	if len(text) <= length {
		return text
	}
	return text[len(text)-length:]
}

func taskFindTeam(ctx context.Context, db *sql.DB, id int64) (*int64, error) {
	var team int64
	err := db.QueryRowContext(ctx, `SELECT id FROM teams WHERE id = $1`, id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &team, err
}

func taskEvent(ctx context.Context, d *live.Deps, class string, team int64) error {
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Events\` + class, Args: handoff.Args{"teamId": team}})
}

func taskNotify(ctx context.Context, d *live.Deps, team *int64, class string, args handoff.Args) error {
	if team == nil {
		return nil
	}
	args["notifiable"] = handoff.Model("Team", *team)
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\` + class, Args: args})
}

func taskMovedToOtherNode(ctx context.Context, d *live.Deps, kind string, id int64) bool {
	host, err := os.Hostname()
	if err != nil {
		return false
	}
	_, found, err := d.Cache().Get(ctx, "horizon-drain:moved:"+host+":"+kind+":"+strconv.FormatInt(id, 10))
	return err == nil && found
}

func taskURL(ctx context.Context, d *live.Deps, workload *models.NodeWorkload, taskUUID string) (string, error) {
	base, err := taskBaseURL(ctx, d)
	if err != nil {
		return "", err
	}
	project, environment := "", ""
	if workload.EnvironmentID != nil {
		err := d.DB.QueryRowContext(ctx, `SELECT COALESCE(p.uuid, ''), e.uuid FROM environments e LEFT JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, *workload.EnvironmentID).
			Scan(&project, &environment)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	return base + "/project/" + project + "/environment/" + environment + "/cluster-application/" + workload.UUID + "/scheduled-tasks?task_uuid=" + taskUUID, nil
}

func taskBaseURL(ctx context.Context, d *live.Deps) (string, error) {
	var fqdn, ipv4, ipv6 sql.NullString
	if err := d.DB.QueryRowContext(ctx, `SELECT fqdn, public_ipv4, public_ipv6 FROM instance_settings WHERE id = 0`).Scan(&fqdn, &ipv4, &ipv6); err != nil {
		return "", err
	}
	port := cmp.Or(config.Get().Port, "8000")
	switch {
	case fqdn.String != "":
		return fqdn.String, nil
	case ipv4.String != "" && config.Get().Local():
		return "http://localhost:" + port, nil
	case ipv4.String != "":
		return "http://" + ipv4.String + ":" + port, nil
	case ipv6.String != "":
		return "http://[" + ipv6.String + "]:" + port, nil
	}
	return cmp.Or(config.Get().App.URL, "http://localhost"), nil
}
