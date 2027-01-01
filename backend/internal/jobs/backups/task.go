package backups

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodetask"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/stopping"
	"app/internal/throttle"
	"app/models"
)

const (
	maxTaskOutput        = 5 * 1024 * 1024
	workerTimeoutMargin  = 120 * time.Second
	lockTimeoutMargin    = 300 * time.Second
	disableAfterFailures = 10
	disableAfter         = 24 * time.Hour
	taskFailed           = `App\Notifications\ScheduledTask\TaskFailed`
)

func init() {
	live.Register("ScheduledTaskJob", scheduledTask, live.Options{
		Tries: 3, MaxExceptions: 1, Backoff: []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second},
		Overlap: &live.Overlap{Key: taskLock, Dropped: dropOccurrence},
		Limits: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
			t, _, err := loadTask(ctx, d, raw)
			if err != nil {
				return 0, 0, err
			}
			return t.timeout + workerTimeoutMargin, t.timeout + lockTimeoutMargin, nil
		},
		Failed: scheduledTaskFailed,
	})
}

type task struct {
	id                       int64
	uuid, name, command      string
	container                sql.NullString
	enabled, shell           bool
	timeout                  time.Duration
	team                     sql.NullInt64
	model                    string // Application or Service. Empty when the resource is gone.
	resource                 int64
	resourceUUID, buildPack  string
	project, environmentUUID sql.NullString
}

func taskLock(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	var args struct{ Task handoff.ModelRef }
	err := json.Unmarshal(raw, &args)
	return "scheduled-task-" + strconv.FormatInt(args.Task.ID, 10), err
}

func loadTask(ctx context.Context, d *live.Deps, raw json.RawMessage) (*task, occurrence, error) {
	var args struct {
		Task handoff.ModelRef
		occurrence
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, args.occurrence, err
	}
	t := &task{id: args.Task.ID}
	var service, application sql.NullInt64
	var timeout int64
	err := d.DB.QueryRowContext(ctx, `SELECT t.uuid, t.name, t.command, t.container, t.enabled, COALESCE(t.use_shell, true), COALESCE(t.timeout, 300), t.team_id, s.id, a.id,
			COALESCE(s.uuid, a.uuid, ''), COALESCE(a.build_pack, ''), p.uuid, e.uuid
		FROM scheduled_tasks t LEFT JOIN services s ON s.id = t.service_id AND s.deleted_at IS NULL LEFT JOIN applications a ON a.id = t.application_id AND a.deleted_at IS NULL
		LEFT JOIN environments e ON e.id = COALESCE(s.environment_id, a.environment_id) LEFT JOIN projects p ON p.id = e.project_id
		WHERE t.id = $1`, t.id).
		Scan(&t.uuid, &t.name, &t.command, &t.container, &t.enabled, &t.shell, &timeout, &t.team, &service, &application, &t.resourceUUID, &t.buildPack, &t.project, &t.environmentUUID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, args.occurrence, live.ErrMissingModel
	}
	t.timeout = time.Duration(timeout) * time.Second
	if service.Valid {
		t.model, t.resource = "Service", service.Int64
	} else if application.Valid {
		t.model, t.resource = "Application", application.Int64
	}
	return t, args.occurrence, err
}

func scheduledTask(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	if handled, err := nodetask.RunIfWorkload(ctx, d, raw); err != nil || handled {
		return err
	}
	t, due, err := loadTask(ctx, d, raw)
	if err != nil {
		return err
	}
	// The command may have run before the worker was lost, so it does not run again.
	if live.Attempt(ctx) > 1 {
		return live.Fail(errors.New("The worker stopped while this task was running. The task is not run again late."))
	}
	deliveries := schedule.Deliveries{Deps: d}
	if due.UUID != nil && !t.enabled {
		return deliveries.Skip(ctx, *due.UUID)
	}
	redact := newRedactor(ctx, d, t.model, t.resource)
	if due.UUID != nil {
		if claimed, err := deliveries.Claim(ctx, *due.UUID, live.ID(ctx)); err != nil || !claimed {
			return err
		}
	}
	run := &taskRun{task: t, Deps: d, started: d.Now(), redact: redact}
	err = run.run(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // PHP kills the job at its timeout. The failed hook ends the execution.
	}
	if err != nil {
		message := redact(err.Error())
		if run.output != nil {
			message = *run.output
		}
		if err := run.update(ctx, apiwrite.M("status", "failed", "message", message)); err != nil {
			return err
		}
		err = errors.New(redact(err.Error()))
	} else if due.UUID != nil {
		if err := deliveries.Complete(ctx, *due.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if run.team != nil {
		if err := event(ctx, d, "ScheduledTaskDone", *run.team); err != nil {
			return err
		}
	}
	finished := d.Now()
	seconds := phpvalue.Round(finished.Sub(run.started).Seconds(), 2)
	return errors.Join(err, run.update(ctx, apiwrite.M("finished_at", phptime.DateTime(finished), "duration", seconds)))
}

type taskRun struct {
	*task
	*live.Deps
	started   time.Time
	redact    redactor
	team      *int64
	execution int64
	output    *string
}

func (r *taskRun) update(ctx context.Context, values *apiwrite.Map) error {
	if r.execution == 0 {
		return nil
	}
	return updateRow[models.ScheduledTaskExecution](ctx, r.Deps, r.execution, values)
}

// updateRow is $model->update(). PHP writes nothing when the row was deleted meanwhile.
func updateRow[T models.Model](ctx context.Context, d *live.Deps, id int64, values *apiwrite.Map) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[T](u.Ctx, "id=$1", id)
		if err != nil || row == nil {
			return err
		}
		return models.Update(u.Ctx, row, values)
	})
}

func (r *taskRun) run(ctx context.Context) error {
	if r.model == "" {
		return errors.New("ScheduledTaskJob failed: No resource found.")
	}
	team, err := findTeam(ctx, r.DB, r.task.team)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf(`No query results for model [App\Models\Team] %d`, r.task.team.Int64)
	}
	r.team = team
	resource, err := stopping.LoadResource(ctx, r.DB, r.model, r.resource, nil)
	if err != nil {
		return err
	}
	if resource == nil || resource.Server == nil {
		return errors.New(`Attempt to read property "settings" on null`)
	}
	gone := false
	if err := r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		task, err := models.Lock[models.ScheduledTask](u.Ctx, r.id)
		if gone = err == nil && task == nil; err != nil || gone {
			return err
		}
		execution, err := models.Create[models.ScheduledTaskExecution](u.Ctx, apiwrite.M("uuid", executionID(ctx, 24), "scheduled_task_id", r.id, "started_at", phptime.DateTime(r.started), "retry_count", int64(0)))
		if err == nil {
			r.execution = execution.ID
		}
		return err
	}); err != nil || gone {
		return err
	}
	if event(ctx, r.Deps, "ScheduledTaskDone", *team) != nil {
		log.Print("backups: cannot tell the browser about a new task execution")
	}

	containers, err := r.containers(ctx, resource)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return r.update(ctx, apiwrite.M("status", "skipped", "message", "Skipped: the resource has no running container."))
	}
	if len(containers) > 1 && (r.container.String == "" || r.container.String == "0") {
		return errors.New("ScheduledTaskJob failed: More than one container exists but no container name was provided.")
	}
	for _, name := range containers {
		if len(containers) == 1 || r.container.Valid && name == r.container.String || matchesComposeService(name, r.container.String, resource.UUID) {
			return r.execute(ctx, resource.Server, name)
		}
	}
	return errors.New("ScheduledTaskJob failed: No valid container was found. Is the container name correct?")
}

func (r *taskRun) execute(ctx context.Context, server *stopping.Server, container string) error {
	docker := "docker"
	if server.IsNonRoot() {
		docker = "sudo docker"
	}
	command, err := r.containerCommand()
	if err != nil {
		return err
	}
	out, err := r.Remote.Run(ctx, server.Server.Server, []string{boundedCommand(docker + " exec " + remote.Quote(container) + " " + command)},
		remote.Opts{NoSudo: true, Timeout: r.timeout, DisableMultiplexing: true})
	if err != nil {
		return err
	}
	text := r.redact(out.Text)
	r.output = &text
	if err := r.update(ctx, apiwrite.M("status", "success", "message", text)); err != nil {
		return err
	}
	if err := notify(ctx, r.Deps, r.team, `ScheduledTask\TaskSuccess`, handoff.Args{"task": handoff.Model("ScheduledTask", r.id), "output": text}); err != nil {
		return err
	}
	recovered, err := r.recordSuccess(ctx)
	if err != nil || !recovered {
		return err
	}
	base, err := baseURL(ctx, r.Deps)
	if err != nil {
		return err
	}
	return notify(ctx, r.Deps, r.team, "ScheduledJobRecovered", handoff.Args{
		"failureEvent": "scheduled_task_failure", "title": "Scheduled task (" + r.name + ") works again.", "webhookEvent": "task_recovered",
		"url":         fmt.Sprintf("%s/project/%s/environment/%s/%s/%s/tasks/%s", base, r.project.String, r.environmentUUID.String, strings.ToLower(r.model), r.resourceUUID, r.uuid),
		"webhookData": map[string]string{"task_name": r.name, "task_uuid": r.uuid}, "resource": handoff.Model(r.model, r.resource),
	})
}

// boundedCommand keeps the exit code of the command and at most 5 MB of its output.
func boundedCommand(command string) string {
	return fmt.Sprintf(`output_file=$(mktemp); trap 'rm -f "$output_file"' EXIT; set +e; set -o pipefail; %s 2>&1 | { head -c %d > "$output_file"; cat > /dev/null; }; exit_code=${PIPESTATUS[0]}; if [ "$(wc -c < "$output_file")" -gt %[3]d ]; then truncate -s %[3]d "$output_file"; printf '`+"\n\n"+`[... Output truncated at 5MB limit ...]' >> "$output_file"; fi; if [ "$exit_code" -eq 0 ]; then cat "$output_file"; else cat "$output_file" >&2; fi; exit $exit_code`,
		command, maxTaskOutput+1, maxTaskOutput)
}

// containerCommand is ScheduledTask::containerCommand().
func (t *task) containerCommand() (string, error) {
	if t.shell {
		return "sh -c " + remote.Quote(t.command), nil
	}
	words, err := splitCommand(t.command)
	if err != nil {
		return "", err
	}
	if len(words) == 0 {
		return "", errors.New("The command is empty.")
	}
	return remote.QuoteAll(words), nil
}

// splitCommand splits like a POSIX shell, but expands nothing.
func splitCommand(command string) ([]string, error) {
	var words []string
	var word []byte // Nil between two words.
	var quote byte
	for i := 0; i < len(command); i++ {
		char := command[i]
		var next byte
		more := i+1 < len(command)
		if more {
			next = command[i+1]
		}
		switch {
		case quote == '\'' || quote == '"':
			if char == quote {
				quote = 0
			} else if quote == '"' && char == '\\' && more && strings.IndexByte("\"\\$`", next) >= 0 {
				word = append(word, next)
				i++
			} else {
				word = append(word, char)
			}
		case char == '\\' && more && next == '\n':
			i++
		case strings.IndexByte(" \t\n\r\v\f", char) >= 0:
			if word != nil {
				words, word = append(words, string(word)), nil
			}
		default:
			if word == nil {
				word = []byte{}
			}
			if char == '\'' || char == '"' {
				quote = char
			} else if char == '\\' && more {
				word = append(word, next)
				i++
			} else {
				word = append(word, char)
			}
		}
	}
	if quote != 0 {
		return nil, errors.New("The command has a quote that is not closed.")
	}
	if word != nil {
		words = append(words, string(word))
	}
	return words, nil
}

// containers returns the names of the containers in which the task can run.
func (r *taskRun) containers(ctx context.Context, resource *stopping.Resource) ([]string, error) {
	if r.model == "Service" {
		var names []string
		for _, table := range []string{"service_applications", "service_databases"} {
			rows, err := r.DB.QueryContext(ctx, `SELECT name || '-' || $2 FROM `+table+` WHERE service_id = $1 AND deleted_at IS NULL AND status LIKE '%running%' ORDER BY id`, r.resource, resource.UUID)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					return nil, err
				}
				names = append(names, name)
			}
			if err := rows.Err(); err != nil {
				return nil, err
			}
		}
		return names, nil
	}
	containers, err := stopping.Deps{Env: r.ServerEnv()}.ApplicationContainers(ctx, resource.Server, resource.UUID, 0, false)
	if err != nil {
		return nil, err
	}
	containers = slices.DeleteFunc(containers, func(c stopping.Container) bool { return c.State != "running" })
	named := r.container.Valid && strings.TrimSpace(r.container.String) != "" && slices.ContainsFunc(containers, func(c stopping.Container) bool { return bareName(c) == r.container.String })
	if !named && r.buildPack != "dockercompose" {
		containers = servingContainer(containers)
	} else if !named {
		containers = onePerComposeService(containers)
	}
	names := make([]string, len(containers))
	for i, c := range containers {
		names[i] = bareName(c)
	}
	return names, nil
}

func bareName(c stopping.Container) string { return strings.ReplaceAll(c.Names, "/", "") }

// servingContainer is selectServingContainer(): the newest container that is ready.
func servingContainer(running []stopping.Container) []stopping.Container {
	ready := slices.DeleteFunc(slices.Clone(running), func(c stopping.Container) bool {
		return strings.Contains(c.Status, "(health: starting)") || strings.Contains(c.Status, "(unhealthy)")
	})
	if len(ready) == 0 {
		ready = running
	}
	if len(ready) == 0 {
		return nil
	}
	created := func(c stopping.Container) int64 {
		at, err := time.Parse("2006-01-02 15:04:05 -0700", c.CreatedAt[:min(25, len(c.CreatedAt))])
		if err != nil {
			return 0
		}
		return at.Unix()
	}
	best := ready[0]
	for _, c := range ready[1:] {
		if created(c) > created(best) {
			best = c
		}
	}
	return []stopping.Container{best}
}

var composeService = regexp.MustCompile(`(?:^|,)com\.docker\.compose\.service=([^,]*)`)

// onePerComposeService is oneContainerPerComposeService().
func onePerComposeService(containers []stopping.Container) []stopping.Container {
	seen := map[string]bool{}
	return slices.DeleteFunc(containers, func(c stopping.Container) bool {
		key := c.Names
		if match := composeService.FindStringSubmatch(c.Labels); match != nil {
			key = match[1]
		}
		found := seen[key]
		seen[key] = true
		return found
	})
}

// matchesComposeService is containerNameMatchesComposeService().
func matchesComposeService(name, service, uuid string) bool {
	if strings.HasPrefix(name, service+"-"+uuid) {
		return true
	}
	replica, ok := strings.CutPrefix(name, uuid+"-"+service+"-")
	return ok && replica != "" && strings.Trim(replica, "0123456789") == ""
}

// recordSuccess ends the failure streak. It reports true when the team knows about the failure.
func (t *task) recordSuccessOn(ctx context.Context, d *live.Deps) (bool, error) {
	if _, err := d.DB.ExecContext(ctx, `UPDATE scheduled_tasks SET consecutive_failures = 0, failing_since = NULL, updated_at = $2
		WHERE id = $1 AND (consecutive_failures > 0 OR failing_since IS NOT NULL)`, t.id, phptime.DateTime(d.Now())); err != nil {
		return false, err
	}
	return throttle.Release(ctx, d.DB, throttle.Subject{Model: "ScheduledTask", ID: t.id}, taskFailed)
}

func (r *taskRun) recordSuccess(ctx context.Context) (bool, error) {
	return r.recordSuccessOn(ctx, r.Deps)
}

// recordFailure counts a failed run. It disables a task that failed too often for too long.
func (t *task) recordFailure(ctx context.Context, d *live.Deps) (disabled bool, err error) {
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
	if enabled && failures >= disableAfterFailures && !since.After(now.Add(-disableAfter)) {
		disabled = true
		if _, err := tx.ExecContext(ctx, `UPDATE scheduled_tasks SET enabled = false, disabled_reason = $2 WHERE id = $1`, t.id,
			fmt.Sprintf("Disabled automatically after %d failed runs in a row since %s UTC.", failures, phptime.DateTime(since))); err != nil {
			return false, err
		}
	}
	return disabled, tx.Commit()
}

func scheduledTaskFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	if handled, err := nodetask.FailedIfWorkload(ctx, d, raw, cause); err != nil || handled {
		return err
	}
	t, due, err := loadTask(ctx, d, raw)
	if errors.Is(err, live.ErrMissingModel) {
		return nil
	}
	if err != nil {
		return err
	}
	if due.UUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Fail(ctx, *due.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if movedToOtherNode(ctx, d, "scheduled_task", t.id) {
		return nil
	}
	redact := newRedactor(ctx, d, t.model, t.resource)
	message := redact(reason(cause))
	// Only a run that did not reach its end still has an open execution.
	if _, err := d.DB.ExecContext(ctx, `UPDATE scheduled_task_executions SET status = 'failed', message = $2, error_details = '', finished_at = $3::timestamp, updated_at = $3::timestamp WHERE uuid = $1 AND finished_at IS NULL`,
		executionID(ctx, 24), fmt.Sprintf("Job permanently failed after %d attempts: %s", live.Attempt(ctx), message), phptime.DateTime(d.Now())); err != nil {
		return err
	}
	disabled, err := t.recordFailure(ctx, d)
	if err != nil {
		log.Printf("backups: cannot record the failure of task %s", t.uuid)
	}
	team, err := findTeam(ctx, d.DB, t.team)
	if err != nil {
		return err
	}
	return notify(ctx, d, team, `ScheduledTask\TaskFailed`, handoff.Args{"task": handoff.Model("ScheduledTask", t.id), "output": message, "disabled": disabled})
}
