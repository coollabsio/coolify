package storages

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storages"
	"app/models"
)

// deleteBackup is DeleteScheduledVolumeBackup: it deletes the archives on the server and on S3, and then the schedule.
// The archives that were deleted before a failure stay recorded.
func (t *target) deleteBackup(backup *apiwrite.Record) error {
	c := t.call
	release, err := storages.LockSchedule(c.Unit, backup)
	if err != nil {
		return err
	}
	defer release()
	executions, err := models.List[models.ScheduledVolumeBackupExecution](c.Ctx, "created_at DESC, id", "scheduled_volume_backup_id=$1", backup.ID())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(executions, storages.IsActiveExecution) {
		return storages.BackupConflict(storages.ActiveBackup)
	}
	var files []string
	for _, execution := range executions {
		if name := phpvalue.OrEmpty(execution.Filename); !execution.LocalStorageDeleted && apiwrite.Bool(name) {
			files = append(files, name)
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
		return storages.BackupConflict("The server is unavailable, so local backup archives cannot be deleted.")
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
		return storages.BackupConflict(failure.Message)
	}
	return err
}

// deleteCopies deletes the copies of an execution. The storage gives a reason that the API can show.
func (t *target) deleteCopies(execution *models.ScheduledVolumeBackupExecution) error {
	c := t.call
	if err := c.Commit(); err != nil {
		return err
	}
	d := &live.Deps{DB: c.Effects.Writer, HTTP: c.HTTP, Write: c.Service, Now: c.Now, Key: c.Crypt}
	err := backupstorage.Volume.DeleteCopies(c.Ctx, d, execution.ID)
	if text, shown := backupstorage.Reason(err); shown {
		return storages.BackupConflict(text)
	}
	return err
}
