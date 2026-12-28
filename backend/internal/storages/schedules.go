package storages

import (
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/models"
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

func IsActiveExecution(execution *models.ScheduledVolumeBackupExecution) bool {
	return execution.Status == "running" || execution.StopRecoveryPending || execution.S3CleanupPending
}

// DeleteSchedule is DeleteScheduledVolumeBackup without the archives. They stay on the server and on S3.
func DeleteSchedule(u *apiwrite.Unit, backup *apiwrite.Record) error {
	release, err := LockSchedule(u, backup)
	if err != nil {
		return err
	}
	defer release()
	executions, err := models.List[models.ScheduledVolumeBackupExecution](u.Ctx, "id", "scheduled_volume_backup_id=$1", backup.ID())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(executions, IsActiveExecution) {
		return BackupConflict(ActiveBackup)
	}
	return u.Delete(backup)
}
