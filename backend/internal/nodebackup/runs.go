package nodebackup

import (
	"context"

	"app/internal/backupschedules"
	"app/internal/live"
	"app/models"
)

// DeleteDatabaseRun deletes one finished dump, and its file in S3 with deleteS3. Call it after the request committed, because it sends
// requests to the storage.
func DeleteDatabaseRun(ctx context.Context, d *live.Deps, run *models.ScheduledDatabaseBackupExecution, deleteS3 bool) error {
	if run.Status == "running" {
		return backupschedules.Refusal("Wait for the backup to finish before deleting it.")
	}
	files := &backupschedules.Files{Deps: d, KeepLocal: true} // A cluster keeps no backup on the server.
	return files.DeleteExecution(ctx, run.ID, deleteS3)
}

// DeleteVolumeRun is DeleteDatabaseRun for a volume backup.
func DeleteVolumeRun(ctx context.Context, d *live.Deps, run *models.ScheduledVolumeBackupExecution, deleteS3 bool) error {
	remote := *run
	remote.LocalStorageDeleted = true // A cluster keeps no backup on the server.
	files := &backupschedules.Files{Deps: d}
	return files.DeleteVolumeExecution(ctx, &remote, deleteS3)
}
