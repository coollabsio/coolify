package misc

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

// backupSchedule is a schedule of volume or database backups.
type backupSchedule struct {
	backupstorage.Kind
	id      int64
	timeout sql.NullInt64
}

// backupSchedules lists the volume schedules and then the database schedules of a resource.
func backupSchedules(ctx context.Context, d *live.Deps, r *stopping.Resource) ([]backupSchedule, error) {
	var out []backupSchedule
	for _, kind := range []backupstorage.Kind{backupstorage.Volume, backupstorage.Database} {
		query, args := `SELECT b.id, b.timeout FROM scheduled_volume_backups b JOIN (`+storagesOf+`) s ON b.backupable_type=s.type AND b.backupable_id=s.id
 ORDER BY s.n, s.kind, s.id, b.id`, []any{r.Class, r.ID}
		if kind == backupstorage.Database {
			query = `SELECT b.id, b.timeout FROM scheduled_database_backups b WHERE b.database_type=$1 AND b.database_id=$2 ORDER BY b.id`
			switch r.Class {
			case `App\Models\Service`, `App\Models\Application`:
				owner := "service_id"
				if r.Class == `App\Models\Application` {
					owner = "application_id"
				}
				query = `SELECT b.id, b.timeout FROM scheduled_database_backups b JOIN service_databases p ON p.id=b.database_id
 WHERE b.database_type='App\Models\ServiceDatabase' AND $1::text IS NOT NULL AND p.` + owner + `=$2 AND p.deleted_at IS NULL ORDER BY p.id, b.id`
			}
		}
		rows, err := d.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			s := backupSchedule{Kind: kind}
			if err := rows.Scan(&s.id, &s.timeout); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, s)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// usesFileStorage reports backups on an SFTP, FTPS or WebDAV storage, which only PHP can delete.
func usesFileStorage(ctx context.Context, d *live.Deps, schedules []backupSchedule) (bool, error) {
	for _, s := range schedules {
		if found, err := s.NeedsPHP(ctx, d, s.id); err != nil || found {
			return found, err
		}
	}
	return false, nil
}

// deleteBackupFiles deletes the backup files of a resource on its server and on S3, with their schedules. One failed
// schedule does not stop the others.
func deleteBackupFiles(ctx context.Context, d *live.Deps, r *stopping.Resource, server *stopping.Server) error {
	schedules, err := backupSchedules(ctx, d, r)
	if err != nil {
		return err
	}
	var failures []string
	for _, s := range schedules {
		if err := deleteSchedule(ctx, d, s, server); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if message := err.Error(); !slices.Contains(failures, message) {
				failures = append(failures, message)
			}
		}
	}
	if len(failures) == 0 {
		return nil
	}
	warn("backup cleanup of %s %d failed for %d schedules", r.Class, r.ID, len(failures))
	return tell(ctx, d, r.TeamID, "'"+r.Name+"' was removed from Coolify, but some of its backup files could not be deleted and may still exist on the server or on S3. Coolify no longer manages them. Error: "+
		remote.Redact(strings.Join(failures, " "), nil, nil))
}

// deleteSchedule is DeleteScheduledDatabaseBackup and DeleteScheduledVolumeBackup.
func deleteSchedule(ctx context.Context, d *live.Deps, s backupSchedule, server *stopping.Server) error {
	if s.Kind == backupstorage.Volume {
		release, ok, err := environment(d).Cache.Lock(ctx, "laravel-queue-overlap:volume-backup-"+itoa(s.id), time.Duration(s.timeout.Int64+300)*time.Second)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("Wait for the queued or running storage backup to finish before deleting this schedule.")
		}
		defer release()
		var busy bool
		if err := d.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM scheduled_volume_backup_executions
 WHERE scheduled_volume_backup_id=$1 AND (status='running' OR stop_recovery_pending OR s3_cleanup_pending))`, s.id).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return errors.New("Wait for the running storage backup and recovery operations to finish before deleting this schedule.")
		}
	}
	if server != nil {
		files, err := column[string](ctx, d.DB, `SELECT filename FROM `+s.Executions+` WHERE `+s.ScheduleKey+`=$1 AND NOT local_storage_deleted
 AND coalesce(filename, '') NOT IN ('', '0') ORDER BY created_at DESC, id`, s.id)
		if err != nil {
			return err
		}
		if err := backupstorage.DeleteLocal(ctx, d, server.Server.Server, true, files...); err != nil {
			return err
		}
	}
	executions, err := column[int64](ctx, d.DB, `SELECT x.id FROM `+s.Executions+` x WHERE x.`+s.ScheduleKey+`=$1
 AND EXISTS(SELECT 1 FROM `+s.Replicas+` r WHERE r.execution_id=x.id AND `+backupstorage.LiveCopy+`) ORDER BY x.created_at DESC, x.id`, s.id)
	if err != nil {
		return err
	}
	for _, id := range executions {
		if err := deleteCopies(ctx, d, s, id); err != nil {
			return err
		}
	}
	_, err = d.DB.ExecContext(ctx, `DELETE FROM `+s.Schedules+` WHERE id=$1`, s.id)
	return err
}

// deleteCopies is deleteS3Copies() of one execution.
func deleteCopies(ctx context.Context, d *live.Deps, s backupSchedule, execution int64) error {
	type copy struct {
		id       int64
		storage  sql.NullInt64
		filename string
	}
	rows, err := d.DB.QueryContext(ctx, `SELECT r.id, r.s3_storage_id, coalesce(x.filename, '') FROM `+s.Replicas+` r JOIN `+s.Executions+` x ON x.id=r.execution_id
 WHERE x.id=$1 AND `+backupstorage.LiveCopy+` ORDER BY r.id`, execution)
	if err != nil {
		return err
	}
	defer rows.Close()
	var copies []copy
	for rows.Next() {
		var c copy
		if err := rows.Scan(&c.id, &c.storage, &c.filename); err != nil {
			return err
		}
		copies = append(copies, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	remove := func() error {
		for _, c := range copies {
			storages, err := backupstorage.Load(ctx, d, "id", "id=$1", c.storage)
			if err != nil {
				return err
			}
			if len(storages) == 0 {
				return errors.New("The S3 storage used by an existing backup is unavailable.")
			}
			if strings.TrimSpace(c.filename) != "" {
				if storages[0].Unreadable {
					return errors.New("One or more S3 backup files could not be deleted.")
				}
				if err := storages[0].DeleteObjects(ctx, d, []string{c.filename}); err != nil {
					return err
				}
			}
			if err := s.MarkDeleted(ctx, d, []int64{c.id}); err != nil {
				return err
			}
		}
		return nil
	}
	failed := remove()
	// The columns of the execution summarize its copies, also after a failure.
	return errors.Join(failed, s.RefreshSummary(ctx, d, execution))
}
