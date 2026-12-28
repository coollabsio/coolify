package models

import "time"

// BackupScheduleColumns are the columns that the backup schedules share.
type BackupScheduleColumns struct {
	ID                            int64      `db:"id" json:"id"`
	UUID                          string     `db:"uuid" json:"uuid"`
	Enabled                       bool       `db:"enabled" json:"enabled"`
	SaveS3                        bool       `db:"save_s3" json:"save_s3"`
	Frequency                     string     `db:"frequency" json:"frequency"`
	S3StorageID                   *int64     `db:"s3_storage_id" json:"s3_storage_id"`
	TeamID                        int64      `db:"team_id" json:"team_id"`
	CreatedAt                     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                     *time.Time `db:"updated_at" json:"updated_at"`
	Timeout                       int64      `db:"timeout" json:"timeout"`
	DisableLocalBackup            bool       `db:"disable_local_backup" json:"disable_local_backup"`
	MissingBackupNotificationDays int64      `db:"missing_backup_notification_days" json:"missing_backup_notification_days"`
}
