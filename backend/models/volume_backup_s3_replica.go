package models

import "time"

// VolumeBackupS3Replica is a row of volume_backup_s3_replicas.
type VolumeBackupS3Replica struct {
	ID               int64      `db:"id" json:"id"`
	ExecutionID      int64      `db:"execution_id" json:"execution_id"`
	S3StorageID      *int64     `db:"s3_storage_id" json:"s3_storage_id"`
	S3Uploaded       *bool      `db:"s3_uploaded" json:"s3_uploaded"`
	S3StorageDeleted bool       `db:"s3_storage_deleted" json:"s3_storage_deleted"`
	Message          *string    `db:"message" json:"message"`
	CreatedAt        *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt        *time.Time `db:"updated_at" json:"updated_at"`
}

func (VolumeBackupS3Replica) TableName() string  { return "volume_backup_s3_replicas" }
func (VolumeBackupS3Replica) RecordKind() string { return "volume_backup_s3_replica" }
