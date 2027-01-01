package models

import "time"

// ScheduledDatabaseBackup is a row of scheduled_database_backups.
type ScheduledDatabaseBackup struct {
	BackupScheduleColumns
	Description                              *string    `db:"description" json:"description"`
	DatabaseBackupRetentionAmountLocally     int64      `db:"database_backup_retention_amount_locally" json:"database_backup_retention_amount_locally"`
	DatabaseType                             string     `db:"database_type" json:"database_type"`
	DatabaseID                               int64      `db:"database_id" json:"database_id"`
	DatabasesToBackup                        *string    `db:"databases_to_backup" json:"databases_to_backup"`
	DumpAll                                  bool       `db:"dump_all" json:"dump_all"`
	DatabaseBackupRetentionDaysLocally       int64      `db:"database_backup_retention_days_locally" json:"database_backup_retention_days_locally"`
	DatabaseBackupRetentionMaxStorageLocally string     `db:"database_backup_retention_max_storage_locally" json:"database_backup_retention_max_storage_locally"`
	DatabaseBackupRetentionAmountS3          int64      `db:"database_backup_retention_amount_s3" json:"database_backup_retention_amount_s3"`
	DatabaseBackupRetentionDaysS3            int64      `db:"database_backup_retention_days_s3" json:"database_backup_retention_days_s3"`
	DatabaseBackupRetentionMaxStorageS3      string     `db:"database_backup_retention_max_storage_s3" json:"database_backup_retention_max_storage_s3"`
	LastExecutionAt                          *time.Time `db:"last_execution_at" json:"last_execution_at"`
}

func (ScheduledDatabaseBackup) TableName() string  { return "scheduled_database_backups" }
func (ScheduledDatabaseBackup) RecordKind() string { return "scheduled_database_backup" }
