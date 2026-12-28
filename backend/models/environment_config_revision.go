package models

import "time"

// EnvironmentConfigRevision is a row of environment_config_revisions.
type EnvironmentConfigRevision struct {
	ID              int64      `db:"id" json:"id"`
	UUID            string     `db:"uuid" json:"uuid"`
	LinkID          int64      `db:"link_id" json:"link_id"`
	Trigger         string     `db:"trigger" json:"trigger"`
	CommitSha       *string    `db:"commit_sha" json:"commit_sha"`
	FileHash        *string    `db:"file_hash" json:"file_hash"`
	FileContents    *Secret    `db:"file_contents" json:"-"`
	CreatedBy       *int64     `db:"created_by" json:"created_by"`
	StateHash       *string    `db:"state_hash" json:"state_hash"`
	FormatVersion   *int64     `db:"format_version" json:"format_version"`
	Plan            *JSON      `db:"plan" json:"plan"`
	Status          string     `db:"status" json:"status"`
	Error           *string    `db:"error" json:"error"`
	ApprovedBy      *int64     `db:"approved_by" json:"approved_by"`
	ApprovedAt      *time.Time `db:"approved_at" json:"approved_at"`
	DeleteData      *JSON      `db:"delete_data" json:"delete_data"`
	HeldDeployments *JSON      `db:"held_deployments" json:"held_deployments"`
	StartedAt       *time.Time `db:"started_at" json:"started_at"`
	AppliedAt       *time.Time `db:"applied_at" json:"applied_at"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
}

func (EnvironmentConfigRevision) TableName() string  { return "environment_config_revisions" }
func (EnvironmentConfigRevision) RecordKind() string { return "environment_config_revision" }
