package backups

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/live"
)

// BeforeUpdate is UpdateCoolify::backupDatabase(): it backs up the database of the instance without the lock of the
// job, and fails when there is no backup. Call it with ready first, before the caller changes anything: that only
// checks that Go can make the backup.
func BeforeUpdate(ctx context.Context, d *live.Deps, ready bool) error {
	var id int64
	var wanted bool
	err := d.DB.QueryRowContext(ctx, `SELECT b.id, b.enabled AND coalesce((SELECT is_backup_before_update_enabled FROM instance_settings WHERE id = 0), false)
		FROM scheduled_database_backups b JOIN standalone_postgresqls p ON p.id = b.database_id AND p.deleted_at IS NULL
		WHERE b.database_type = 'App\Models\StandalonePostgresql' AND b.database_id = 0 ORDER BY b.id LIMIT 1`).Scan(&id, &wanted)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !wanted {
		return nil
	}
	if err != nil {
		return err
	}
	if ready {
		if needs, err := backupstorage.Database.NeedsPHP(ctx, d, id); err != nil || needs {
			return errors.Join(err, live.ErrRunInPHP)
		}
		return nil
	}
	b, err := loadDatabaseSchedule(ctx, d, id)
	if err != nil {
		return err
	}
	r := &databaseRun{databaseSchedule: b, deadline: d.Now().Add(seconds(b.timeout)), trigger: "before_update"}
	err = r.run(ctx)
	if updateErr := r.update(ctx, apiwrite.M("finished_at", stamp(d.Now()))); updateErr != nil {
		return updateErr
	}
	if r.team != nil {
		if err := event(ctx, d, "BackupCreated", *r.team); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	var status, message sql.NullString
	err = d.DB.QueryRowContext(ctx, "SELECT status, message FROM scheduled_database_backup_executions WHERE id = $1", r.execution).Scan(&status, &message)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if status.String == "success" {
		return nil
	}
	reason := ""
	if message.String != "" && message.String != "0" {
		reason = " Error: " + message.String
	}
	return errors.New("The database backup failed, so the update was not started." + reason + ` You can turn off "Backup before update" in Settings > Backup to update without a backup.`)
}
