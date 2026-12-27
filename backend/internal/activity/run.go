package activity

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/redaction"
	"app/internal/remote"
)

// Task holds the arguments of CoolifyTask.
type Task struct {
	Activity     handoff.ModelRef `json:"activity"`
	IgnoreErrors bool             `json:"ignore_errors"`
	Event        string           `json:"call_event_on_finish"`
	EventData    any              `json:"call_event_data"`
	Timeout      int64            `json:"timeout"`
}

// timeoutMargin is the number of seconds between the limits of the remote command, the job and the worker.
const timeoutMargin = 300

// LongTimeout is CoolifyTask::longRunningTimeoutSeconds(), for a command that can run until the SSH command timeout, such as
// an image pull or a restore. The remote command ends before the job, and the job before the limit of the worker.
func LongTimeout() time.Duration {
	worker, err := strconv.Atoi(os.Getenv(config.WorkerKey("TIMEOUT")))
	if err != nil {
		worker = 39600
	}
	worker = min(max(worker, 36600), 85800)
	return time.Duration(min(remote.ConfigFromEnv().CommandTimeout+timeoutMargin, worker-timeoutMargin)) * time.Second
}

// throttle limits the writes while a command prints output.
const throttle = 200 * time.Millisecond

// Run is CoolifyTask::handle(). It runs the stored command and saves its output while it arrives.
func Run(ctx context.Context, s *apiwrite.Service, now func() time.Time, t Task) error {
	r, err := load(ctx, s, t.Activity.ID)
	if err != nil {
		return err
	}
	// A retry of the queue must not run an import again that Coolify stopped.
	if !r.stopRequested() {
		if kind := r.text("type"); kind != Inline && kind != Command {
			return errors.New("Incompatible Activity to run a remote command.")
		}
		if err := t.run(ctx, s, now, r); err != nil {
			return err
		}
	}
	return forget(ctx, s, now(), r.id)
}

func (t Task) run(ctx context.Context, s *apiwrite.Service, now func() time.Time, r *row) error {
	command, err := r.command(s)
	if err != nil {
		return err
	}
	server, err := serverByUUID(ctx, s, r.text("server_uuid"))
	if err != nil {
		return err
	}
	hide := r.redactor(ctx, s)
	output := newOutput(ctx, s, now, r, hide)
	result, err := s.Remote.Stream(ctx, server, command, remote.StreamOpts{RawStderr: true, OnOutput: output.add, OnStart: output.started})
	// The rows must also show the end of a command whose job was canceled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	output.finish(ctx)
	if err != nil {
		return err
	}
	if output.err != nil {
		return output.err
	}

	failure := func() error {
		if result.Code == 0 || t.IgnoreErrors {
			return nil
		}
		return errors.New(hide(result.Stderr))
	}
	report := []any{"exitCode", int64(result.Code), "stdout", hide(result.Stdout), "stderr", hide(result.Stderr)}
	stored, err := load(ctx, s, r.id)
	if err != nil {
		return err
	}
	if reason := transportFailures[result.Code]; reason != "" && !stored.stopRequested() {
		stopped, err := r.stopImport(ctx, s, now(), reason)
		if err != nil {
			return err
		}
		if stopped {
			r.merge(report...)
			if err := r.save(ctx, s, now(), "properties", "description"); err != nil {
				return err
			}
			return failure()
		}
	}

	status := Finished
	if result.Code != 0 || r.text("status") == Failed {
		status = Failed
	}
	r.merge(append(report, "status", status)...)
	// Coolify can stop an import while this task runs. Keep the status and the message of the stop.
	if stored.stopRequested() {
		for _, key := range []string{stopRequestedProperty, "error"} {
			if stored.properties.Has(key) {
				r.merge(key, stored.properties.Get(key))
			}
		}
		r.merge("status", Failed)
	}
	if err := r.save(ctx, s, now(), "properties", "description"); err != nil {
		return err
	}
	t.finished(ctx, s, r)
	return failure()
}

// Fail is CoolifyTask::failed(). It runs once, after the last attempt.
func Fail(ctx context.Context, s *apiwrite.Service, now time.Time, t Task, cause error) error {
	r, err := load(ctx, s, t.Activity.ID)
	if err != nil {
		return err
	}
	message := remote.Redact(cause.Error(), nil, nil)
	if apiwrite.Blank(cause.Error()) {
		message = "Job permanently failed"
	}
	stopped, err := r.stopImport(ctx, s, now, message)
	if err != nil {
		return err
	}
	if stopped {
		return forget(ctx, s, now, r.id)
	}
	r.merge("status", Failed)
	// The error of a stopped import explains the stop.
	if !r.stopRequested() {
		r.merge("error", message)
	}
	r.merge("failed_at", iso8601(now))
	if err := r.save(ctx, s, now, "properties"); err != nil {
		return err
	}
	if err := forget(ctx, s, now, r.id); err != nil {
		return err
	}
	t.finished(ctx, s, r)
	return nil
}

// forget removes the command after the last attempt, because it can contain secrets.
func forget(ctx context.Context, s *apiwrite.Service, now time.Time, id int64) error {
	r, err := load(ctx, s, id)
	if errors.Is(err, ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if !r.properties.Has("command") && !r.properties.Has("command_encrypted") {
		return nil
	}
	r.properties.Delete("command", "command_encrypted")
	return r.save(ctx, s, now, "properties")
}

// The first parameter of the events that a task can finish with. The others take "data".
var (
	teamEvents = []string{"ApplicationConfigurationChanged", "ApplicationStatusChanged", "BackupCreated", "CloudflareTunnelConfigured",
		"DatabaseProxyStopped", "FileStorageChanged", "ProxyStatusChangedUI", "ScheduledTaskDone", "SentinelRestarted", "ServerValidated",
		"ServiceChecked", "ServiceStatusChanged"}
	userEvents = []string{"DatabaseStatusChanged"}
)

// finished is dispatchFinishEvent().
func (t Task) finished(ctx context.Context, s *apiwrite.Service, r *row) {
	if t.Event == "" {
		return
	}
	data := t.EventData
	parameter := "data"
	switch {
	case slices.Contains(teamEvents, t.Event):
		parameter = "teamId"
		if data == nil {
			data = r.properties.Get("team_id")
		}
	case slices.Contains(userEvents, t.Event):
		parameter = "userId"
		fallthrough
	default:
		if data == nil && r.causerID.Valid {
			data = r.causerID.Int64
		}
	}
	push(ctx, s, handoff.Job{Class: `App\Events\` + t.Event, Args: handoff.Args{parameter: data}})
}

func dispatchEvent(ctx context.Context, s *apiwrite.Service, name string, data any) {
	push(ctx, s, handoff.Job{Class: `App\Events\` + name, Args: handoff.Args{"data": data}})
}

// push logs its error, because a lost event must not fail the task.
func push(ctx context.Context, s *apiwrite.Service, job handoff.Job) {
	if s.Queue.Push(ctx, job) != nil {
		log.Printf("cannot dispatch the event %s of a remote process", handoff.ShortName(job.Class))
	}
}

func serverByUUID(ctx context.Context, s *apiwrite.Service, uuid string) (*remote.Server, error) {
	var id int64
	err := s.Effects.Writer.QueryRowContext(ctx, "SELECT id FROM servers WHERE uuid=$1 AND deleted_at IS NULL", uuid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New(`No query results for model [App\Models\Server].`)
	}
	if err != nil {
		return nil, err
	}
	return remote.LoadServer(ctx, s.Effects.Writer, id)
}

// redactor hides the secrets of the application or service that the activity runs for. It hides
// everything when the secrets are not known. It reads them for the first text only.
func (r *row) redactor(ctx context.Context, s *apiwrite.Service) func(string) string {
	hide := sync.OnceValue(func() func(string) string {
		secrets, err := r.secrets(ctx, s)
		if err != nil {
			return func(string) string { return remote.Redacted }
		}
		return secrets.Redact
	})
	return func(text string) string { return hide()(text) }
}

func (r *row) secrets(ctx context.Context, s *apiwrite.Service) (redaction.Secrets, error) {
	db := s.Effects.Writer
	none := redaction.Secrets{}
	of := func(model string, id int64) (redaction.Secrets, error) {
		return redaction.LogSecrets(ctx, s, model, id, redaction.LogOptions{})
	}
	find := func(query string, arg any) (id int64, err error) {
		if err = db.QueryRowContext(ctx, query, arg).Scan(&id); errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return id, err
	}
	subject := map[string]struct{ model, query string }{
		`App\Models\Application`:        {"Application", "SELECT id FROM applications WHERE id=$1 AND deleted_at IS NULL"},
		`App\Models\Service`:            {"Service", "SELECT id FROM services WHERE id=$1 AND deleted_at IS NULL"},
		`App\Models\ServiceApplication`: {"Service", "SELECT service_id FROM service_applications WHERE id=$1 AND deleted_at IS NULL"},
		`App\Models\ServiceDatabase`:    {"Service", "SELECT service_id FROM service_databases WHERE id=$1 AND deleted_at IS NULL"},
	}[r.subjectType.String]
	if subject.model != "" {
		id, err := find(subject.query, r.subjectID.Int64)
		if err != nil {
			return none, err
		}
		if id != 0 {
			return of(subject.model, id)
		}
	}
	uuid, _ := r.properties.Get("type_uuid").(string)
	if uuid == "" {
		return none, nil
	}
	for _, kind := range []struct{ model, table string }{{"Service", "services"}, {"Application", "applications"}} {
		id, err := find("SELECT id FROM "+kind.table+" WHERE uuid=$1 AND deleted_at IS NULL", uuid)
		if err != nil {
			return none, err
		}
		if id != 0 {
			return of(kind.model, id)
		}
	}
	return none, nil
}
