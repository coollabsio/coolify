package models

import "time"

// S3Storage is a row of s3_storages.
type S3Storage struct {
	ID                   int64      `db:"id" json:"id"`
	UUID                 string     `db:"uuid" json:"uuid"`
	Name                 string     `db:"name" json:"name"`
	Description          *string    `db:"description" json:"description"`
	Region               string     `db:"region" json:"region"`
	Key                  Secret     `db:"key" json:"-"`
	Secret               Secret     `db:"secret" json:"-"`
	Bucket               *string    `db:"bucket" json:"bucket"`
	Endpoint             *string    `db:"endpoint" json:"endpoint"`
	TeamID               int64      `db:"team_id" json:"team_id"`
	CreatedAt            *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt            *time.Time `db:"updated_at" json:"updated_at"`
	IsUsable             bool       `db:"is_usable" json:"is_usable"`
	UnusableEmailSent    bool       `db:"unusable_email_sent" json:"unusable_email_sent"`
	UsePathStyleEndpoint bool       `db:"use_path_style_endpoint" json:"use_path_style_endpoint"`
	Type                 string     `db:"type" json:"type"`
	PrivateKeyID         *int64     `db:"private_key_id" json:"private_key_id"`
	SftpHostKey          *string    `db:"sftp_host_key" json:"sftp_host_key"`
	SkipTLSVerification  bool       `db:"skip_tls_verification" json:"skip_tls_verification"`
}

func (S3Storage) TableName() string  { return "s3_storages" }
func (S3Storage) RecordKind() string { return "s3_storage" }
