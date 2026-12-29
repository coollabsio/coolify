package backups

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/models"
)

func init() {
	live.RegisterAction(`Shared\DeleteScheduledVolumeBackup`, deleteVolumeSchedule, live.Options{Timeout: 5 * time.Minute})
}

// deleteVolumeSchedule deletes a schedule whose volume or directory is gone, with its archives. After an error the manager
// queues it again an hour later.
func deleteVolumeSchedule(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Backup handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	var schedule *models.ScheduledVolumeBackup
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		schedule, err = models.Lock[models.ScheduledVolumeBackup](u.Ctx, args.Backup.ID)
		return err
	}); err != nil {
		return err
	}
	if schedule == nil {
		return live.ErrMissingModel
	}
	id, err := volumeServer(ctx, d.DB, schedule.BackupableType, schedule.BackupableID)
	if err != nil {
		return err
	}
	files := &backupschedules.Files{Deps: d, Cache: d.Cache()}
	if id != nil {
		if files.Server, err = remote.LoadServer(ctx, d.DB, *id); err != nil {
			return err
		}
	}
	if err := files.DeleteVolumeSchedule(ctx, &backupschedules.Volume{ScheduledVolumeBackup: schedule}, true, true); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("backups: cannot delete the volume schedule %d: %v", args.Backup.ID, err)
	}
	return nil
}
