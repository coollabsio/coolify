package models

import "time"

// DatabaseBackupS3Replica is a row of database_backup_s3_replicas.
type DatabaseBackupS3Replica struct {
	ID               int64      `db:"id" json:"id"`
	ExecutionID      int64      `db:"execution_id" json:"execution_id"`
	S3StorageID      *int64     `db:"s3_storage_id" json:"s3_storage_id"`
	S3Uploaded       *bool      `db:"s3_uploaded" json:"s3_uploaded"`
	S3StorageDeleted bool       `db:"s3_storage_deleted" json:"s3_storage_deleted"`
	Message          *string    `db:"message" json:"message"`
	CreatedAt        *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt        *time.Time `db:"updated_at" json:"updated_at"`
}

func (DatabaseBackupS3Replica) TableName() string  { return "database_backup_s3_replicas" }
func (DatabaseBackupS3Replica) RecordKind() string { return "database_backup_s3_replica" }
