package backups

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
)

// MovedMessage is the result of a run that horizon:drain stopped.
const MovedMessage = "Stopped: moved to another worker node."

// Run is a scheduled task or backup that a node runs now.
type Run struct {
	Kind, Resource, UUID string
	Server               *remote.Server // Nil when it is gone.
	containers           []string
	schedule, execution  int64
	executions           sqltext.SQL // The table.
	lock                 string
	job                  handoff.Job
}

// Running lists the runs of a node, one for each schedule.
func Running(ctx context.Context, d *live.Deps, host string) (runs []*Run, err error) {
	for _, kind := range []func(context.Context, *live.Deps, string) ([]*Run, error){runningTasks, runningDatabaseBackups, runningVolumeBackups} {
		found, err := kind(ctx, d, host)
		if err != nil {
			return nil, err
		}
		runs = append(runs, found...)
	}
	return runs, nil
}

func runningOf(ctx context.Context, d *live.Deps, query sqltext.SQL, host string, make func(r *Run, class string, resource int64) (server *int64, err error)) ([]*Run, error) {
	type row struct {
		*Run
		class    string
		resource int64
	}
	rows, err := d.DB.QueryContext(ctx, query, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []row
	for rows.Next() {
		r := row{Run: &Run{}}
		if err := rows.Scan(&r.execution, &r.UUID, &r.schedule, &r.Resource, &r.class, &r.resource); err != nil {
			return nil, err
		}
		if n := len(found); n == 0 || found[n-1].schedule != r.schedule { // The oldest one of each schedule.
			found = append(found, r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var runs []*Run
	for _, r := range found {
		server, err := make(r.Run, r.class, r.resource)
		if err == nil && server != nil {
			r.Server, err = loadServer(ctx, d.DB, *server)
		}
		if err != nil {
			return nil, err
		}
		runs = append(runs, r.Run)
	}
	return runs, nil
}

func runningTasks(ctx context.Context, d *live.Deps, host string) ([]*Run, error) {
	return runningOf(ctx, d, `SELECT e.id, e.uuid, t.id, t.name, CASE WHEN t.application_id IS NOT NULL THEN 'App\Models\Application' ELSE 'App\Models\Service' END, COALESCE(t.application_id, t.service_id, 0)
		FROM scheduled_task_executions e JOIN scheduled_tasks t ON t.id = e.scheduled_task_id WHERE e.worker_host = $1 AND e.status = 'running' ORDER BY t.id, e.id`, host,
		func(r *Run, class string, resource int64) (*int64, error) {
			r.Kind, r.executions, r.lock = "scheduled_task", "scheduled_task_executions", `App\Jobs\ScheduledTaskJob:scheduled-task-`+itoa(r.schedule)
			r.job = handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", r.schedule)}}
			return databaseServer(ctx, d.DB, class, resource)
		})
}

func runningDatabaseBackups(ctx context.Context, d *live.Deps, host string) ([]*Run, error) {
	return runningOf(ctx, d, `SELECT e.id, e.uuid, b.id, b.uuid, b.database_type, b.database_id
		FROM scheduled_database_backup_executions e JOIN scheduled_database_backups b ON b.id = e.scheduled_database_backup_id WHERE e.worker_host = $1 AND e.status = 'running' ORDER BY b.id, e.id`, host,
		func(r *Run, class string, resource int64) (*int64, error) {
			r.Kind, r.executions, r.lock = "database_backup", "scheduled_database_backup_executions", `App\Jobs\DatabaseBackupJob:database-backup-`+itoa(r.schedule)
			r.job = handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", r.schedule)}}
			r.containers = []string{"backup-of-" + r.UUID}
			model := strings.TrimPrefix(class, `App\Models\`)
			table := stopping.Tables[model]
			if model == "ServiceDatabase" {
				table = "service_databases"
			}
			if table != "" {
				err := d.DB.QueryRowContext(ctx, `SELECT name FROM `+sqltext.Name(table)+` WHERE id = $1 AND deleted_at IS NULL`, resource).Scan(&r.Resource)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, err
				}
			}
			return databaseServer(ctx, d.DB, class, resource)
		})
}

// The archive and stream helpers have the name volume-backup-*, and the upload has volume-upload-*. Without its archive helper
// the backup script ends, and its trap starts the containers that it stopped.
func runningVolumeBackups(ctx context.Context, d *live.Deps, host string) ([]*Run, error) {
	return runningOf(ctx, d, `SELECT e.id, e.uuid, b.id, COALESCE(v.name, f.fs_path, 'Unknown storage'), b.backupable_type, b.backupable_id
		FROM scheduled_volume_backup_executions e JOIN scheduled_volume_backups b ON b.id = e.scheduled_volume_backup_id
		LEFT JOIN local_persistent_volumes v ON v.id = b.backupable_id AND b.backupable_type = 'App\Models\LocalPersistentVolume'
		LEFT JOIN local_file_volumes f ON f.id = b.backupable_id AND b.backupable_type = 'App\Models\LocalFileVolume'
		WHERE e.worker_host = $1 AND e.status = 'running' ORDER BY b.id, e.id`, host,
		func(r *Run, class string, resource int64) (*int64, error) {
			r.Kind, r.executions, r.lock = "volume_backup", "scheduled_volume_backup_executions", volumeLockKey(r.schedule)
			r.job = handoff.Job{Class: `App\Jobs\VolumeBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", r.schedule)}}
			r.containers = []string{"volume-backup-" + r.UUID, "volume-upload-" + r.UUID}
			return volumeServer(ctx, d.DB, class, resource)
		})
}

func movedKey(host, kind string, id int64) string {
	return "horizon-drain:moved:" + host + ":" + kind + ":" + itoa(id)
}

// MarkMoved keeps a run that is stopped next from sending a failure notification.
func (r *Run) MarkMoved(ctx context.Context, d *live.Deps, host string, ttl time.Duration) error {
	return d.Cache().Put(ctx, movedKey(host, r.Kind, r.schedule), "1", ttl)
}

// RemoveHelpers removes the containers of the run on its server.
func (r *Run) RemoveHelpers(ctx context.Context, d *live.Deps) {
	if r.Server == nil || len(r.containers) == 0 {
		return
	}
	names := make([]string, len(r.containers))
	for i, name := range r.containers {
		names[i] = remote.Quote(name)
	}
	if _, err := d.Remote.Run(ctx, r.Server, []string{"docker rm -f " + strings.Join(names, " ") + " >/dev/null 2>&1 || true"}, remote.Opts{IgnoreErrors: true}); err != nil {
		log.Printf("backups: cannot remove the helpers of the %s %s", r.Kind, r.UUID)
	}
}

// Ended tells that the job of the run released its lock. A new run would be dropped before that.
func (r *Run) Ended(ctx context.Context, d *live.Deps) (bool, error) {
	release, free, err := d.Cache().Lock(ctx, "laravel-queue-overlap:"+r.lock, time.Second)
	if err == nil && free {
		release()
	}
	return free, err
}

// Restart queues the run again. problem tells why it did not.
func (r *Run) Restart(ctx context.Context, d *live.Deps) (problem string, err error) {
	now := d.Now().UTC().Format(time.DateTime)
	var status string
	err = d.DB.QueryRowContext(ctx, `SELECT status FROM `+r.executions+` WHERE id = $1`, r.execution).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && status != "running" && status != "failed" {
		return "Ended with status " + status + " before it was stopped.", nil
	}
	if _, err := d.DB.ExecContext(ctx, `UPDATE `+r.executions+` SET status = 'failed', message = $2, finished_at = COALESCE(finished_at, $3::timestamp), updated_at = $3::timestamp WHERE id = $1`, r.execution, MovedMessage, now); err != nil {
		return "", err
	}
	return "", d.Queue.Push(ctx, r.job)
}
