package backups

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/models"
)

// BeforeUpdate is UpdateCoolify::backupDatabase(): it backs up the database of the instance without the lock of the
// job, and fails when there is no backup. Call it with ready first, before the caller changes anything: that only
// checks that Go can make the backup.
func BeforeUpdate(ctx context.Context, d *live.Deps) error {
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
	b, err := loadDatabaseSchedule(ctx, d, id)
	if err != nil {
		return err
	}
	r := &databaseRun{databaseSchedule: b, deadline: d.Now().Add(seconds(b.timeout)), trigger: "before_update"}
	err = r.run(ctx)
	if updateErr := r.update(ctx, apiwrite.M("finished_at", phptime.DateTime(d.Now()))); updateErr != nil {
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
	execution, err := models.Find[models.ScheduledDatabaseBackupExecution](d.Write.Context(ctx), r.execution)
	if err != nil {
		return err
	}
	reason := ""
	if execution != nil {
		if execution.Status == "success" {
			return nil
		}
		if message := phpvalue.OrEmpty(execution.Message); message != "" && message != "0" {
			reason = " Error: " + message
		}
	}
	return errors.New("The database backup failed, so the update was not started." + reason + ` You can turn off "Backup before update" in Settings > Backup to update without a backup.`)
}
