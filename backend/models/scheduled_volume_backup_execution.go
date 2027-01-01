package models

import "time"

// ScheduledVolumeBackupExecution is a row of scheduled_volume_backup_executions.
type ScheduledVolumeBackupExecution struct {
	ID                      int64      `db:"id" json:"id"`
	UUID                    string     `db:"uuid" json:"uuid"`
	ScheduledVolumeBackupID int64      `db:"scheduled_volume_backup_id" json:"scheduled_volume_backup_id"`
	S3StorageID             *int64     `db:"s3_storage_id" json:"s3_storage_id"`
	Status                  string     `db:"status" json:"status"`
	Message                 *string    `db:"message" json:"message"`
	Size                    int64      `db:"size" json:"size"`
	Filename                *string    `db:"filename" json:"filename"`
	StopContainerIDs        *JSON      `db:"stop_container_ids" json:"stop_container_ids"`
	StopRecoveryPending     bool       `db:"stop_recovery_pending" json:"stop_recovery_pending"`
	S3CleanupPending        bool       `db:"s3_cleanup_pending" json:"s3_cleanup_pending"`
	FinishedAt              *time.Time `db:"finished_at" json:"finished_at"`
	LocalStorageDeleted     bool       `db:"local_storage_deleted" json:"local_storage_deleted"`
	S3StorageDeleted        bool       `db:"s3_storage_deleted" json:"s3_storage_deleted"`
	S3Uploaded              *bool      `db:"s3_uploaded" json:"s3_uploaded"`
	CreatedAt               *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt               *time.Time `db:"updated_at" json:"updated_at"`
	RecoveryLastAttemptAt   *time.Time `db:"recovery_last_attempt_at" json:"recovery_last_attempt_at"`
	RecoveryError           *string    `db:"recovery_error" json:"recovery_error"`
	RecoveryNeedsAttention  bool       `db:"recovery_needs_attention" json:"recovery_needs_attention"`
	WorkerHost              *string    `db:"worker_host" json:"-"`
	SHA256                  *string    `db:"sha256" json:"sha256"`
}

func (ScheduledVolumeBackupExecution) TableName() string  { return "scheduled_volume_backup_executions" }
func (ScheduledVolumeBackupExecution) RecordKind() string { return "scheduled_volume_backup_execution" }
