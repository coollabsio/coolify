package apiwritestorages

import (
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/remote"
)

const (
	defaultBackupTimeout = 36000 // ScheduledVolumeBackup::DEFAULT_TIMEOUT, also the default of the column.
	liveCopies           = "s3_uploaded AND NOT s3_storage_deleted"
)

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
	if err := t.refuseFileStorages(backup); err != nil {
		return err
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

// refuseFileStorages stops before any archive is deleted: only PHP can delete a copy on SFTP, FTPS or WebDAV.
func (t *target) refuseFileStorages(backup *apiwrite.Record) error {
	found, err := t.call.Exists(`volume_backup_s3_replicas r JOIN scheduled_volume_backup_executions x ON x.id=r.execution_id JOIN s3_storages s ON s.id=r.s3_storage_id
 WHERE x.scheduled_volume_backup_id=$1 AND r.s3_uploaded AND NOT r.s3_storage_deleted AND s.type<>'s3'`, backup.ID())
	if err == nil && found {
		err = conflict("One or more backup files could not be deleted from the SFTP, FTPS or WebDAV storage.")
	}
	return err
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

// deleteCopies is deleteS3Copies().
func (t *target) deleteCopies(execution *apiwrite.Record) error {
	c := t.call
	copies, err := c.List("volume_backup_s3_replica", "id", "execution_id=$1 AND "+liveCopies, execution.ID())
	if err != nil || len(copies) == 0 {
		return err
	}
	failed := func() error {
		for _, copy := range copies {
			if copy.Raw("s3_storage_id") == nil {
				return conflict("The S3 storage used by an existing backup is unavailable.")
			}
			if strings.TrimSpace(execution.Text("filename")) != "" {
				storage, err := outbound.LoadStorage(c.Ctx, c.Effects.Writer, c.Crypt, apiwrite.Int(copy.Raw("s3_storage_id")))
				if err == nil {
					_, err = c.HTTP.S3(c.Ctx, storage, "DeleteObject", strings.TrimLeft(execution.Text("filename"), "/"), nil, nil)
				}
				if err != nil {
					return conflict("One or more S3 backup files could not be deleted.")
				}
			}
			if err := copy.Set("s3_storage_deleted", true); err != nil {
				return err
			}
			if err := c.Save(copy); err != nil {
				return err
			}
			if err := c.Commit(); err != nil {
				return err
			}
		}
		return nil
	}()
	if reason := conflict(""); failed != nil && !errors.As(failed, &reason) {
		return failed
	}
	// The columns of the execution summarize its copies, also after a failure.
	all, err := c.List("volume_backup_s3_replica", "id", "execution_id=$1", execution.ID())
	if err != nil {
		return err
	}
	uploaded, deleted, hasUploaded := true, true, false
	for _, copy := range all {
		if apiwrite.Bool(copy.Raw("s3_uploaded")) {
			hasUploaded, deleted = true, deleted && apiwrite.Bool(copy.Raw("s3_storage_deleted"))
		} else {
			uploaded = false
		}
	}
	if err := execution.Fill(apiwrite.M("s3_uploaded", uploaded, "s3_storage_deleted", hasUploaded && deleted)); err != nil {
		return err
	}
	return errors.Join(c.Save(execution), c.Commit(), failed)
}
