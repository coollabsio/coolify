package models

// ScheduledVolumeBackup is a row of scheduled_volume_backups.
type ScheduledVolumeBackup struct {
	BackupScheduleColumns
	BackupableType             string `db:"backupable_type" json:"backupable_type"`
	BackupableID               int64  `db:"backupable_id" json:"backupable_id"`
	StopDuringBackup           bool   `db:"stop_during_backup" json:"stop_during_backup"`
	RetentionAmountLocally     int64  `db:"retention_amount_locally" json:"retention_amount_locally"`
	RetentionDaysLocally       int64  `db:"retention_days_locally" json:"retention_days_locally"`
	RetentionMaxStorageLocally string `db:"retention_max_storage_locally" json:"retention_max_storage_locally"`
	RetentionAmountS3          int64  `db:"retention_amount_s3" json:"retention_amount_s3"`
	RetentionDaysS3            int64  `db:"retention_days_s3" json:"retention_days_s3"`
	RetentionMaxStorageS3      string `db:"retention_max_storage_s3" json:"retention_max_storage_s3"`
}

func (ScheduledVolumeBackup) TableName() string  { return "scheduled_volume_backups" }
func (ScheduledVolumeBackup) RecordKind() string { return "scheduled_volume_backup" }
