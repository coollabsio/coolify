package storages

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/remote"
	"app/models"
)

// deleteBackup deletes the requested archives on the server and on S3, and then the schedule. The archives that were deleted before a
// failure stay recorded. The reason of a failure is a 409.
func (t *target) deleteBackup(schedule *models.ScheduledVolumeBackup, local, copies bool) error {
	c := t.call
	var server *remote.Server
	if local {
		var err error
		server, err = t.server()
		if err != nil && !errors.Is(err, errNoServer) && !errors.Is(err, remote.ErrServerNotFound) {
			return err
		}
	}
	cache, err := c.Cache()
	if err != nil {
		return err
	}
	c.SlowReply(10 * time.Minute)
	// The deletion runs SSH and has its own transactions.
	if err := c.Commit(); err != nil {
		return err
	}
	files := &backupschedules.Files{Deps: live.ForCall(c), Server: server, Cache: cache}
	err = files.DeleteVolumeSchedule(c.Ctx, &backupschedules.Volume{ScheduledVolumeBackup: schedule}, local, copies)
	if refused, ok := errors.AsType[backupschedules.Refusal](err); ok {
		return apiwrite.FailMessage(409, string(refused))
	}
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return apiwrite.FailMessage(409, failed.Message)
	}
	if text, shown := backupstorage.Reason(err); shown {
		return apiwrite.FailMessage(409, text)
	}
	return err
}
