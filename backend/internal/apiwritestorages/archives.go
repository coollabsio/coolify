package apiwritestorages

import (
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/remote"
)

const defaultBackupTimeout = 36000 // ScheduledVolumeBackup::DEFAULT_TIMEOUT, also the default of the column.

// conflict is a failure that destroy() replies with status 409.
type conflict string

func (e conflict) Error() string { return string(e) }

const activeBackup = "Wait for the running storage backup and recovery operations to finish before deleting this schedule."

// lockSchedule stops the backups of a schedule until release.
func lockSchedule(u *apiwrite.Unit, backup *apiwrite.Record) (release func(), err error) {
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
		err = conflict("Wait for the queued or running storage backup to finish before deleting this schedule.")
	}
	return release, err
}

func isActive(execution *apiwrite.Record) bool {
	return execution.Text("status") == "running" || apiwrite.Bool(execution.Raw("stop_recovery_pending")) || apiwrite.Bool(execution.Raw("s3_cleanup_pending"))
}

// DeleteSchedule is DeleteScheduledVolumeBackup without the archives. They stay on the server and on S3.
func DeleteSchedule(u *apiwrite.Unit, backup *apiwrite.Record) error {
	release, err := lockSchedule(u, backup)
	if err != nil {
		return err
	}
	defer release()
	executions, err := u.List("scheduled_volume_backup_execution", "id", "scheduled_volume_backup_id=$1", backup.ID())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(executions, isActive) {
		return conflict(activeBackup)
	}
	return u.Delete(backup)
}

// deleteBackup is DeleteScheduledVolumeBackup: it deletes the archives on the server and on S3, and then the schedule.
// The archives that were deleted before a failure stay recorded.
func (t *target) deleteBackup(backup *apiwrite.Record) error {
	c := t.call
	release, err := lockSchedule(c.Unit, backup)
	if err != nil {
		return err
	}
	defer release()
	executions, err := c.List("scheduled_volume_backup_execution", "created_at DESC, id", "scheduled_volume_backup_id=$1", backup.ID())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(executions, isActive) {
		return conflict(activeBackup)
	}
	var files []string
	for _, execution := range executions {
		if !apiwrite.Bool(execution.Raw("local_storage_deleted")) && apiwrite.Bool(execution.Raw("filename")) {
			files = append(files, execution.Text("filename"))
		}
	}
	if len(files) > 0 {
		if err := t.deleteFiles(files); err != nil {
			return err
		}
	}
	for _, execution := range executions {
		if err := t.deleteCopies(execution); err != nil {
			return err
		}
	}
	if err := c.Delete(backup); err != nil {
		return err
	}
	// Another backup of this schedule must not start before the schedule is gone.
	return c.Commit()
}

// deleteFiles deletes the archives on the server.
func (t *target) deleteFiles(files []string) error {
	server, err := t.server()
	if errors.Is(err, errNoServer) {
		return conflict("The server is unavailable, so local backup archives cannot be deleted.")
	}
	if err != nil {
		return err
	}
	c := t.call
	if err := c.Commit(); err != nil {
		return err
	}
	err = backupstorage.DeleteLocal(c.Ctx, &live.Deps{Remote: c.Remote}, server, true, files...)
	if failure := (*remote.Error)(nil); errors.As(err, &failure) {
		return conflict(failure.Message)
	}
	return err
}

// deleteCopies deletes the copies of an execution. The storage gives a reason that the API can show.
func (t *target) deleteCopies(execution *apiwrite.Record) error {
	c := t.call
	if err := c.Commit(); err != nil {
		return err
	}
	d := &live.Deps{DB: c.Effects.Writer, HTTP: c.HTTP, Write: c.Service, Now: c.Now, Key: c.Crypt}
	err := backupstorage.Volume.DeleteCopies(c.Ctx, d, execution.ID())
	if text, shown := backupstorage.Reason(err); shown {
		return conflict(text)
	}
	return err
}
