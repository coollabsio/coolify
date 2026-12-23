package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/stopping"
	"app/internal/throttle"
)

const (
	// CatchUpWindow bounds how late an occurrence can still start.
	CatchUpWindow = 10 * time.Minute
	// StaleAfter is how long a queued occurrence waits before its job counts as lost.
	StaleAfter = time.Hour
	// LateRunMaxAge is how old a lost backup can be to run late.
	LateRunMaxAge  = 24 * time.Hour
	recoveryBatch  = 500
	claimMargin    = 15 * time.Minute
	missedNotice   = "scheduled-occurrence-missed"
	missedInterval = time.Hour
)

// Deliveries is ScheduledJobDeliveryService: each due time of a schedule is one
// row, so a tick that runs twice, or in PHP and Go, starts its job once.
type Deliveries struct{ *live.Deps }

func stamp(t time.Time) string { return t.UTC().Format(time.DateTime) }

func (s Deliveries) stamp() string { return stamp(s.Now()) }

func (s Deliveries) exec(ctx context.Context, query string, args ...any) (int64, error) {
	result, err := s.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Claim reserves an occurrence for one job. The same token can claim again.
func (s Deliveries) Claim(ctx context.Context, uuid, token string) (bool, error) {
	n, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'claimed', claim_token = $2, started_at = $3::timestamp, updated_at = $3::timestamp
		WHERE uuid = $1 AND status IN ('pending', 'enqueued')`, uuid, token, s.stamp())
	if n == 1 || err != nil {
		return n == 1, err
	}
	var claimed bool
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM scheduled_job_deliveries WHERE uuid = $1 AND status = 'claimed' AND claim_token = $2)`, uuid, token).Scan(&claimed)
	return claimed, err
}

// Complete removes a finished occurrence. The schedule state keeps its time.
func (s Deliveries) Complete(ctx context.Context, uuid, token string) error {
	_, err := s.exec(ctx, `DELETE FROM scheduled_job_deliveries WHERE uuid = $1 AND claim_token = $2`, uuid, token)
	return err
}

// Skip ends an occurrence that no job claimed, so that recovery does not publish it again.
func (s Deliveries) Skip(ctx context.Context, uuid string) error {
	_, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'skipped', updated_at = $2 WHERE uuid = $1 AND status IN ('pending', 'enqueued')`, uuid, s.stamp())
	return err
}

// Fail records that the job of a claimed occurrence failed.
func (s Deliveries) Fail(ctx context.Context, uuid, token string) error {
	_, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'failed', updated_at = $3 WHERE uuid = $1 AND claim_token = $2`, uuid, token, s.stamp())
	return err
}

// Occurrence is a due time of a schedule.
type Occurrence struct {
	Key       string // For example scheduled-task:7.
	Frequency string
	Zone      *time.Location
	JobType   string
	Resource  int64
	Payload   map[string]bool
}

type delivery struct {
	id, resource int64
	uuid, key    string
	jobType      string
	status       string
	payload      []byte
	scheduledFor time.Time
	createdAt    time.Time
}

// Publish is recordAndPublish(): it records the newest occurrence in the
// catch-up window and queues its job. It reports false when there is nothing to do.
func (s Deliveries) Publish(ctx context.Context, o Occurrence, now time.Time) (bool, error) {
	id, err := s.record(ctx, o, now, true)
	if err != nil || id == 0 {
		return false, err
	}
	list, err := s.load(ctx, "id = $1", id)
	if err != nil || len(list) == 0 {
		return false, err
	}
	return s.publish(ctx, list[0])
}

// Skipped is recordSkipped(): the occurrence counts as handled, and no job starts.
func (s Deliveries) Skipped(ctx context.Context, o Occurrence, now time.Time) (bool, error) {
	id, err := s.record(ctx, o, now, false)
	return id != 0, err
}

// record returns 0 when no new occurrence is due. Without a delivery row it returns the id of the state.
func (s Deliveries) record(ctx context.Context, o Occurrence, now time.Time, deliver bool) (id int64, err error) {
	cron, err := Parse(o.Frequency)
	if err != nil {
		return 0, err
	}
	at := cron.Previous(now.In(o.Zone), CatchUpWindow)
	if at.IsZero() {
		return 0, nil
	}
	ids := [2]string{}
	for i := range ids {
		if ids[i], err = apiwrite.NewPublicID(); err != nil {
			return 0, err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO scheduled_job_states (uuid, schedule_key, created_at, updated_at) VALUES ($1, $2, $3, $3) ON CONFLICT DO NOTHING`, ids[0], o.Key, s.stamp()); err != nil {
		return 0, err
	}
	var state int64
	var last sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT id, last_scheduled_for FROM scheduled_job_states WHERE schedule_key = $1 FOR UPDATE`, o.Key).Scan(&state, &last); err != nil {
		return 0, err
	}
	if last.Valid && (!last.Time.Before(at) || cron.FixedHours() && sameLocalMinute(last.Time, at, o.Zone)) {
		return 0, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE scheduled_job_states SET last_scheduled_for = $2, updated_at = $3 WHERE id = $1`, state, stamp(at), s.stamp()); err != nil {
		return 0, err
	}
	if !deliver {
		return state, tx.Commit()
	}
	payload := []byte("[]") // An empty PHP array.
	if len(o.Payload) > 0 {
		if payload, err = json.Marshal(o.Payload); err != nil {
			return 0, err
		}
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO scheduled_job_deliveries (uuid, schedule_key, scheduled_for, job_type, resource_id, payload, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $7) RETURNING id`, ids[1], o.Key, stamp(at), o.JobType, o.Resource, string(payload), s.stamp()).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// sameLocalMinute finds the second pass of a local time when daylight saving time ends.
func sameLocalMinute(a, b time.Time, zone *time.Location) bool {
	const layout = "2006-01-02 15:04"
	return a.In(zone).Format(layout) == b.In(zone).Format(layout)
}

func (s Deliveries) load(ctx context.Context, where string, args ...any) (list []delivery, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, uuid, schedule_key, scheduled_for, job_type, resource_id, COALESCE(payload::text, '{}'), status, created_at
		FROM scheduled_job_deliveries WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o delivery
		if err := rows.Scan(&o.id, &o.uuid, &o.key, &o.scheduledFor, &o.jobType, &o.resource, &o.payload, &o.status, &o.createdAt); err != nil {
			return nil, err
		}
		list = append(list, o)
	}
	return list, rows.Err()
}

var resources = map[string]struct{ table, model, class, argument string }{
	"scheduled-task":  {"scheduled_tasks", "ScheduledTask", "ScheduledTaskJob", "task"},
	"database-backup": {"scheduled_database_backups", "ScheduledDatabaseBackup", "DatabaseBackupJob", "backup"},
	"volume-backup":   {"scheduled_volume_backups", "ScheduledVolumeBackup", "VolumeBackupJob", "backup"},
	"docker-cleanup":  {"servers", "Server", "DockerCleanupJob", "server"},
}

func (s Deliveries) publish(ctx context.Context, o delivery) (bool, error) {
	if o.status != "pending" {
		return false, nil
	}
	resource, known := resources[o.jobType]
	found := false
	if known {
		where := ""
		if resource.table == "servers" {
			where = " AND deleted_at IS NULL"
		}
		if err := s.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1%s)`, resource.table, where), o.resource).Scan(&found); err != nil {
			return false, err
		}
	}
	if !found {
		// PHP keeps updated_at: a query builder of a model sets it.
		_, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'skipped', updated_at = $2 WHERE id = $1`, o.id, s.stamp())
		return false, err
	}
	args := handoff.Args{resource.argument: handoff.Model(resource.model, o.resource), "occurrenceUuid": o.uuid}
	if o.jobType == "docker-cleanup" {
		var options struct {
			Volumes  bool `json:"delete_unused_volumes"`
			Networks bool `json:"delete_unused_networks"`
		}
		json.Unmarshal(o.payload, &options) // An empty payload is a JSON list.
		args["manualCleanup"], args["deleteUnusedVolumes"], args["deleteUnusedNetworks"] = false, options.Volumes, options.Networks
	}
	if err := s.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\` + resource.class, Args: args}); err != nil {
		return false, err
	}
	_, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'enqueued', enqueued_at = $2::timestamp, updated_at = $2::timestamp WHERE id = $1 AND status = 'pending'`, o.id, s.stamp())
	return err == nil, err
}

// PublishPending publishes occurrences again that never reached the queue. Nil types mean all.
func (s Deliveries) PublishPending(ctx context.Context, types []string) error {
	list, err := s.load(ctx, `status = 'pending' AND ($1::text[] IS NULL OR job_type = ANY($1)) ORDER BY id LIMIT $2`, types, recoveryBatch)
	if err != nil {
		return err
	}
	for _, o := range list {
		if o.createdAt.Before(s.Now().Add(-StaleAfter)) {
			err = s.recover(ctx, o)
		} else {
			_, err = s.publish(ctx, o)
		}
		if err != nil {
			log.Printf("schedule: cannot publish occurrence %s of %s", o.uuid, o.key)
		}
	}
	return ctx.Err()
}

// RecoverStale runs lost backups late, and reports lost tasks and Docker cleanups.
func (s Deliveries) RecoverStale(ctx context.Context, types []string) error {
	list, err := s.load(ctx, `status = 'enqueued' AND ($1::text[] IS NULL OR job_type = ANY($1)) AND enqueued_at < $2 ORDER BY id LIMIT $3`,
		types, stamp(s.Now().Add(-StaleAfter)), recoveryBatch)
	if err != nil {
		return err
	}
	for _, o := range list {
		if err := s.recover(ctx, o); err != nil {
			log.Printf("schedule: cannot recover occurrence %s of %s", o.uuid, o.key)
		}
	}
	return ctx.Err()
}

// FailInterrupted fails occurrences whose worker can no longer run. The job does
// not run again, because it can have done a part of its work.
func (s Deliveries) FailInterrupted(ctx context.Context, types []string, workerTimeout time.Duration) error {
	_, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'failed', updated_at = $1 WHERE id IN (
		SELECT id FROM scheduled_job_deliveries WHERE status = 'claimed' AND ($2::text[] IS NULL OR job_type = ANY($2)) AND started_at < $3
		ORDER BY id LIMIT $4 FOR UPDATE SKIP LOCKED)`, s.stamp(), types, stamp(s.Now().Add(-workerTimeout-claimMargin)), recoveryBatch)
	return err
}

// recover decides about an occurrence whose job never started.
func (s Deliveries) recover(ctx context.Context, o delivery) error {
	now := s.Now()
	var newer bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM scheduled_job_states WHERE schedule_key = $1 AND last_scheduled_for > $2)
		OR EXISTS (SELECT 1 FROM scheduled_job_deliveries WHERE schedule_key = $1 AND scheduled_for > $2)`, o.key, stamp(o.scheduledFor)).Scan(&newer); err != nil {
		return err
	}
	backup := o.jobType == "database-backup" || o.jobType == "volume-backup"
	late := backup && !newer && !o.scheduledFor.Before(now.Add(-LateRunMaxAge))
	status, column := "failed", "created_at"
	if late {
		status = "pending"
	}
	if o.status == "enqueued" {
		column = "enqueued_at"
	}
	// Only one scheduler can move the occurrence.
	moved, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = $1, updated_at = $2 WHERE id = $3 AND status = $4 AND `+column+` < $5`,
		status, s.stamp(), o.id, o.status, stamp(now.Add(-StaleAfter)))
	if err != nil || moved != 1 {
		return err
	}
	if late {
		o.status = "pending"
		_, err := s.publish(ctx, o)
		return err
	}
	if err := s.reportMissed(ctx, o); err != nil {
		log.Printf("schedule: cannot report the missed occurrence %s of %s", o.uuid, o.key)
	}
	return nil
}

const missedMessage = "Skipped: the queued job did not start within 60 minutes."

// reportMissed records a lost run as a failed execution and tells the team.
func (s Deliveries) reportMissed(ctx context.Context, o delivery) error {
	resource, known := resources[o.jobType]
	if !known {
		return nil
	}
	var kind, event, eventClass, notification, failure string
	values := apiwrite.M("status", "failed", "message", missedMessage, "finished_at", s.stamp())
	args := handoff.Args{}
	var team sql.NullInt64
	switch o.jobType {
	case "scheduled-task":
		kind, event, eventClass, failure = "scheduled_task_execution", "teamId", "ScheduledTaskDone", "scheduled_task_failure"
		notification = `ScheduledTask\TaskFailed`
		args["task"], args["output"] = handoff.Model("ScheduledTask", o.resource), missedMessage
		values.Set("scheduled_task_id", o.resource)
		values.Set("retry_count", int64(0))
	case "docker-cleanup":
		kind, event, eventClass, failure = "docker_cleanup_execution", "execution", "DockerCleanupDone", "docker_cleanup_failure"
		notification = `Server\DockerCleanupFailed`
		args["server"], args["message"] = handoff.Model("Server", o.resource), "Docker cleanup job failed with the following error: "+missedMessage
		values.Set("server_id", o.resource)
	case "database-backup":
		var databaseType, databases sql.NullString
		var databaseID sql.NullInt64
		var all bool
		err := s.DB.QueryRowContext(ctx, `SELECT database_type, database_id, databases_to_backup, dump_all FROM scheduled_database_backups WHERE id = $1`, o.resource).Scan(&databaseType, &databaseID, &databases, &all)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		model := handoff.ShortName(databaseType.String)
		found, err := Exists(ctx, s.DB, model, databaseID.Int64)
		if err != nil || !found {
			return err
		}
		name := databases.String
		if all {
			name, databases.Valid = "all", true
		}
		kind, event, eventClass, failure = "scheduled_database_backup_execution", "teamId", "BackupCreated", "backup_failure"
		notification = `Database\BackupFailed`
		args["backup"], args["database"], args["output"] = handoff.Model("ScheduledDatabaseBackup", o.resource), handoff.Model(model, databaseID.Int64), missedMessage
		args["database_name"] = "unknown"
		values.Set("database_name", nil)
		if databases.Valid {
			args["database_name"] = name
			if Filled(name) {
				values.Set("database_name", limit(name, 250))
			}
		}
		values.Set("scheduled_database_backup_id", o.resource)
		values.Set("local_storage_deleted", false)
	case "volume-backup":
		kind, event, eventClass, failure = "scheduled_volume_backup_execution", "teamId", "BackupCreated", "backup_failure"
		notification = `VolumeBackup\BackupFailed`
		args["backup"], args["output"] = handoff.Model("ScheduledVolumeBackup", o.resource), missedMessage
		values.Set("scheduled_volume_backup_id", o.resource)
	}
	trashed := ""
	if resource.table == "servers" {
		trashed = " AND deleted_at IS NULL"
	}
	err := s.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT team_id FROM %s WHERE id = $1%s`, resource.table, trashed), o.resource).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var execution int64
	if err := s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rec, err := u.Create(kind, values)
		if err == nil {
			execution = rec.ID()
		}
		return err
	}); err != nil {
		return err
	}
	eventArgs := handoff.Args{"teamId": team.Int64}
	if event == "execution" {
		eventArgs = handoff.Args{"execution": handoff.Model("DockerCleanupExecution", execution)}
	}
	if err := s.Queue.Push(ctx, handoff.Job{Class: `App\Events\` + eventClass, Args: eventArgs}); err != nil {
		return err
	}
	if !team.Valid {
		return nil
	}
	if enabled, err := throttle.HasChannel(ctx, s.DB, team.Int64, failure); err != nil || !enabled {
		return err
	}
	args["notifiable"] = handoff.Model("Team", team.Int64)
	before := s.Now().Add(-missedInterval)
	return throttle.SendOnce(ctx, s.DB, throttle.Subject{Model: resource.model, ID: o.resource}, missedNotice, s.Now(), &before, func() error {
		return s.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\` + notification, Args: args})
	})
}

// DeleteOld removes failed and skipped occurrences after 30 days.
func (s Deliveries) DeleteOld(ctx context.Context) error {
	now := s.Now().UTC()
	if _, err := s.exec(ctx, `UPDATE scheduled_job_deliveries SET status = 'failed', updated_at = $1 WHERE status = 'claimed' AND updated_at < $2`, stamp(now), stamp(now.AddDate(0, 0, -2))); err != nil {
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM scheduled_job_deliveries WHERE status IN ('failed', 'skipped') AND created_at < $1`, stamp(now.AddDate(0, 0, -30)))
	return err
}

// Exists finds a database that is not deleted.
func Exists(ctx context.Context, db *sql.DB, model string, id int64) (found bool, err error) {
	table, ok := stopping.Tables[model]
	if model == "ServiceDatabase" {
		table, ok = "service_databases", true
	}
	if !ok {
		return false, nil
	}
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1 AND deleted_at IS NULL)`, id).Scan(&found)
	return found, err
}

// Filled is filled() of a string.
func Filled(text string) bool { return strings.TrimSpace(text) != "" }

// limit is Str::limit().
func limit(text string, length int) string {
	runes := []rune(text)
	if len(runes) <= length {
		return text
	}
	return strings.TrimRight(string(runes[:length]), " \t\n\r\x00\v") + "..."
}
