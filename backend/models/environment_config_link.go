package models

import "time"

// EnvironmentConfigLink is a row of environment_config_links.
type EnvironmentConfigLink struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	EnvironmentID          int64      `db:"environment_id" json:"environment_id"`
	Mode                   string     `db:"mode" json:"mode"`
	SourceType             *string    `db:"source_type" json:"source_type"`
	SourceID               *int64     `db:"source_id" json:"source_id"`
	PrivateKeyID           *int64     `db:"private_key_id" json:"private_key_id"`
	Repository             *string    `db:"repository" json:"repository"`
	Branch                 *string    `db:"branch" json:"branch"`
	FilePath               string     `db:"file_path" json:"file_path"`
	ReadServerID           *int64     `db:"read_server_id" json:"read_server_id"`
	DestinationType        *string    `db:"destination_type" json:"destination_type"`
	DestinationID          *int64     `db:"destination_id" json:"destination_id"`
	WebhookSecret          *Secret    `db:"webhook_secret" json:"-"`
	AutoApply              bool       `db:"auto_apply" json:"auto_apply"`
	SuspendedAt            *time.Time `db:"suspended_at" json:"suspended_at"`
	SuspendedBy            *int64     `db:"suspended_by" json:"suspended_by"`
	CreatedBy              *int64     `db:"created_by" json:"created_by"`
	PendingCommitSha       *string    `db:"pending_commit_sha" json:"pending_commit_sha"`
	PendingHeldDeployments *JSON      `db:"pending_held_deployments" json:"pending_held_deployments"`
	PendingPushedAt        *time.Time `db:"pending_pushed_at" json:"pending_pushed_at"`
	LastAppliedRevisionID  *int64     `db:"last_applied_revision_id" json:"last_applied_revision_id"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (EnvironmentConfigLink) TableName() string  { return "environment_config_links" }
func (EnvironmentConfigLink) RecordKind() string { return "environment_config_link" }
