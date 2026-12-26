package storages

import (
	"slices"
	"time"

	"app/internal/apiwrite"
)

const defaultBackupTimeout = 36000 // ScheduledVolumeBackup::DEFAULT_TIMEOUT, also the default of the column.

// BackupConflict is a failure that destroy() replies with status 409.
type BackupConflict string

func (e BackupConflict) Error() string { return string(e) }

const ActiveBackup = "Wait for the running storage backup and recovery operations to finish before deleting this schedule."

// LockSchedule stops the backups of a schedule until release.
func LockSchedule(u *apiwrite.Unit, backup *apiwrite.Record) (release func(), err error) {
	cache, err := u.Cache()
	if err != nil {
		return nil, err
	}
	timeout := int64(defaultBackupTimeout)
	if backup.Raw("timeout") != nil {
		timeout = apiwrite.Int(backup.Raw("timeout"))
	}
	release, ok, err := cache.Lock(u.Ctx, "laravel-queue-overlap:volume-backup-"+apiwrite.String(backup.ID()), time.Duration(timeout+300)*time.Second)
	if err == nil && !ok {
		err = BackupConflict("Wait for the queued or running storage backup to finish before deleting this schedule.")
	}
	return release, err
}

func IsActiveExecution(execution *apiwrite.Record) bool {
	return execution.Text("status") == "running" || apiwrite.Bool(execution.Raw("stop_recovery_pending")) || apiwrite.Bool(execution.Raw("s3_cleanup_pending"))
}

// DeleteSchedule is DeleteScheduledVolumeBackup without the archives. They stay on the server and on S3.
func DeleteSchedule(u *apiwrite.Unit, backup *apiwrite.Record) error {
	release, err := LockSchedule(u, backup)
	if err != nil {
		return err
	}
	defer release()
	executions, err := u.List("scheduled_volume_backup_execution", "id", "scheduled_volume_backup_id=$1", backup.ID())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(executions, IsActiveExecution) {
		return BackupConflict(ActiveBackup)
	}
	return u.Delete(backup)
}

// SelectedS3 reads the ids of the S3 storages of the schedule.
func SelectedS3(u *apiwrite.Unit, backup *apiwrite.Record) ([]int64, error) {
	if backup.ID() == 0 {
		return nil, nil
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT s3_storage_id FROM scheduled_volume_backup_s3_storage WHERE scheduled_volume_backup_id=$1 ORDER BY id`, backup.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SyncS3 is syncS3Storages(). The first storage is the primary one, and the schedule already has it.
func SyncS3(u *apiwrite.Unit, backup *apiwrite.Record, ids []int64) error {
	selected, err := SelectedS3(u, backup)
	if err != nil {
		return err
	}
	return ReplaceS3(u, backup, selected, ids)
}

func ReplaceS3(u *apiwrite.Unit, backup *apiwrite.Record, selected, ids []int64) error {
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM scheduled_volume_backup_s3_storage WHERE scheduled_volume_backup_id=$1 AND NOT s3_storage_id=ANY($2)`, backup.ID(), ids); err != nil {
		return err
	}
	for _, id := range ids {
		if slices.Contains(selected, id) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO scheduled_volume_backup_s3_storage (scheduled_volume_backup_id, s3_storage_id, created_at, updated_at) VALUES ($1, $2, $3, $3)`,
			backup.ID(), id, u.Now().Format("2006-01-02 15:04:05")); err != nil {
			return err
		}
	}
	return nil
}
