package clusterapplications

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/workload"
	"app/models"
)

var volumeScheduleKeys = []string{
	"frequency", "enabled", "stop_during_backup", "retention_amount_s3", "retention_days_s3", "retention_max_storage_s3",
	"timeout", "missing_backup_notification_days",
}

var volumeRename = map[string]string{"volume": "volume_uuid", "s3_storage": "s3_storage_uuid"}

func volumeShapeRules(optional bool) []apiwrite.FieldRules {
	if !optional {
		return []apiwrite.FieldRules{
			apiwrite.F("volume_uuid", "required", "string"),
			apiwrite.F("frequency", "required", "string"),
			apiwrite.F("s3_storage_uuid", "required", "string"),
		}
	}
	return []apiwrite.FieldRules{
		apiwrite.F("frequency", "sometimes", "string"),
		apiwrite.F("enabled", "sometimes", "boolean"),
		apiwrite.F("stop_during_backup", "sometimes", "boolean"),
		apiwrite.F("s3_storage_uuid", "sometimes", "string"),
		apiwrite.F("retention_amount_s3", "sometimes", "integer", "min:0", "max:10000"),
		apiwrite.F("retention_days_s3", "sometimes", "integer", "min:0"),
		apiwrite.F("retention_max_storage_s3", "sometimes", "numeric", "min:0"),
		apiwrite.F("timeout", "sometimes", "integer", "min:60", "max:36000"),
		apiwrite.F("missing_backup_notification_days", "sometimes", "integer", "min:0", "max:365"),
	}
}

func findVolumeBackup(c *apiwrite.Call, found *models.NodeWorkload) (*models.ScheduledVolumeBackup, error) {
	backup, err := nodebackup.FindVolumeSchedule(c.Unit, found, c.Param("backup_uuid"))
	if err != nil {
		return nil, err
	}
	if backup == nil {
		return nil, apiwrite.FailMessage(404, "Backup schedule not found.")
	}
	return backup, nil
}

func volumeBackupRow(c *apiwrite.Call, team int64, workload *models.NodeWorkload, backup *models.ScheduledVolumeBackup) (*apiwrite.Map, error) {
	volume, err := nodebackup.VolumeScheduleVolume(c.Unit, workload, backup)
	if err != nil {
		return nil, err
	}
	var volumeUUID any
	if volume != nil {
		volumeUUID = volume.UUID
	}
	storage, err := storageByID(c, team, backup.S3StorageID)
	if err != nil {
		return nil, err
	}
	var s3UUID any
	if storage != nil {
		s3UUID = storage.UUID
	}
	return apiwrite.M(
		"uuid", backup.UUID, "volume_uuid", volumeUUID, "frequency", backup.Frequency, "enabled", backup.Enabled,
		"stop_during_backup", backup.StopDuringBackup, "s3_storage_uuid", s3UUID,
		"retention_amount_s3", backup.RetentionAmountS3, "retention_days_s3", backup.RetentionDaysS3,
		"retention_max_storage_s3", apiwrite.Float(backup.RetentionMaxStorageS3),
		"timeout", backup.Timeout, "missing_backup_notification_days", backup.MissingBackupNotificationDays,
		"created_at", models.JSONTime(backup.CreatedAt),
	), nil
}

// ListVolumeBackups lists the volume backup schedules of a cluster application or database.
func ListVolumeBackups(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	backups, err := nodebackup.VolumeSchedules(c.Unit, found, true)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, backup := range backups {
		row, err := volumeBackupRow(c, found.TeamID, found, backup)
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return apiwrite.JSON(200, list)
}

// CreateVolumeBackup creates a volume backup schedule.
func CreateVolumeBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validateFields(in, volumeShapeRules(false), []string{"volume_uuid", "frequency", "s3_storage_uuid"}, nil); err != nil {
		return nil, err
	}
	storages, err := nodebackup.Storages(c.Unit, found.TeamID, nil)
	if err != nil {
		return nil, err
	}
	s3 := findStorageByUUID(storages, in.Text("s3_storage_uuid"))
	volume, err := nodebackup.VolumeOfWorkload(c.Ctx, found.TeamID, found.ID, in.Text("volume_uuid"))
	if err != nil {
		return nil, err
	}
	backup, err := nodebackup.CreateVolumeSchedule(c.Unit, found, volume, in.Text("frequency"), s3, "api", func() (bool, error) {
		return c.P.Allows("write", "", "", ""), nil
	})
	if err != nil {
		return nil, scheduleError(c, err, volumeRename)
	}
	row, err := volumeBackupRow(c, found.TeamID, found, backup)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateVolumeBackup changes a volume backup schedule.
func UpdateVolumeBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	backup, err := findVolumeBackup(c, found)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := append(append([]string{}, volumeScheduleKeys...), "s3_storage_uuid")
	if err := validateFields(in, volumeShapeRules(true), allowed, nil); err != nil {
		return nil, err
	}
	if len(in.Keys()) == 0 {
		return nil, apiwrite.FailMessage(422, "At least one field must be provided.")
	}
	if in.Boolean("stop_during_backup", false) && !backup.StopDuringBackup && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy. A backup that stops the workload needs a token with the deploy permission.")
	}
	var s3 *models.S3Storage
	if in.Has("s3_storage_uuid") {
		storages, err := nodebackup.Storages(c.Unit, found.TeamID, backup.S3StorageID)
		if err != nil {
			return nil, err
		}
		s3 = findStorageByUUID(storages, in.Text("s3_storage_uuid"))
	} else {
		if s3, err = storageByID(c, found.TeamID, backup.S3StorageID); err != nil {
			return nil, err
		}
	}
	if s3 == nil {
		errs := apiwrite.NewErrors()
		errs.Add("s3_storage_uuid", "Select a usable S3 storage of the team.")
		return nil, apiwrite.Invalid(errs)
	}
	input := apiwrite.M(
		"frequency", backup.Frequency, "enabled", backup.Enabled, "stop_during_backup", backup.StopDuringBackup,
		"retention_amount_s3", backup.RetentionAmountS3, "retention_days_s3", backup.RetentionDaysS3,
		"retention_max_storage_s3", backup.RetentionMaxStorageS3, "timeout", backup.Timeout,
		"missing_backup_notification_days", backup.MissingBackupNotificationDays,
	)
	for _, field := range volumeScheduleKeys {
		if in.Has(field) {
			input.Set(field, in.Get(field))
		}
	}
	if err := nodebackup.UpdateVolumeSchedule(c.Unit, found, backup, input, s3, "api", func() (bool, error) {
		return c.P.Allows("write", "", "", ""), nil
	}); err != nil {
		return nil, scheduleError(c, err, volumeRename)
	}
	row, err := volumeBackupRow(c, found.TeamID, found, backup)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// DeleteVolumeBackup deletes a volume backup schedule and its runs.
func DeleteVolumeBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	backup, err := findVolumeBackup(c, found)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	deleteS3 := in.Boolean("delete_s3", false)
	d := live.ForCall(c)
	c.SlowReply(10 * time.Minute)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if err := nodebackup.DeleteVolumeSchedule(c.Ctx, d, found, backup, deleteS3, "api"); err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, refusal.Message)
		}
		return nil, apiwrite.FailMessage(400, err.Error())
	}
	return apiwrite.Message(200, "Backup schedule deleted.")
}

// RunVolumeBackup queues a volume backup now.
func RunVolumeBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	backup, err := findVolumeBackup(c, found)
	if err != nil {
		return nil, err
	}
	if err := nodebackup.RunVolumeScheduleNow(c.Unit, found, backup, "api"); err != nil {
		return nil, scheduleError(c, err, nil)
	}
	return apiwrite.Message(200, "Backup queued.")
}

// VolumeBackupExecutions lists the newest runs of a volume backup schedule.
func VolumeBackupExecutions(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	backup, err := findVolumeBackup(c, found)
	if err != nil {
		return nil, err
	}
	executions, err := models.List[models.ScheduledVolumeBackupExecution](c.Ctx, "id DESC", "scheduled_volume_backup_id=$1", backup.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for i, execution := range executions {
		if i >= 100 {
			break
		}
		var message, filename, uploaded any
		if execution.Message != nil {
			message = *execution.Message
		}
		if execution.Filename != nil {
			filename = *execution.Filename
		}
		if execution.S3Uploaded != nil {
			uploaded = *execution.S3Uploaded
		}
		list = append(list, apiwrite.M("uuid", execution.UUID, "status", execution.Status, "message", message,
			"size", execution.Size, "filename", filename, "s3_uploaded", uploaded,
			"created_at", models.JSONTime(execution.CreatedAt), "finished_at", models.JSONTime(execution.FinishedAt)))
	}
	return apiwrite.JSON(200, list)
}
