package models

import "time"

// ScheduledDatabaseBackupExecution is a row of scheduled_database_backup_executions.
type ScheduledDatabaseBackupExecution struct {
	ID                        int64      `db:"id" json:"id"`
	UUID                      string     `db:"uuid" json:"uuid"`
	Status                    string     `db:"status" json:"status"`
	Message                   *string    `db:"message" json:"message"`
	Size                      *string    `db:"size" json:"size"`
	Filename                  *string    `db:"filename" json:"filename"`
	ScheduledDatabaseBackupID int64      `db:"scheduled_database_backup_id" json:"scheduled_database_backup_id"`
	CreatedAt                 *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                 *time.Time `db:"updated_at" json:"updated_at"`
	DatabaseName              *string    `db:"database_name" json:"database_name"`
	FinishedAt                *time.Time `db:"finished_at" json:"finished_at"`
	LocalStorageDeleted       bool       `db:"local_storage_deleted" json:"local_storage_deleted"`
	S3StorageDeleted          bool       `db:"s3_storage_deleted" json:"s3_storage_deleted"`
	S3Uploaded                *bool      `db:"s3_uploaded" json:"s3_uploaded"`
	WorkerHost                *string    `db:"worker_host" json:"-"`
	SHA256                    *string    `db:"sha256" json:"sha256"`
}

func (ScheduledDatabaseBackupExecution) TableName() string {
	return "scheduled_database_backup_executions"
}
func (ScheduledDatabaseBackupExecution) RecordKind() string {
	return "scheduled_database_backup_execution"
}
