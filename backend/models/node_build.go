package models

import "time"

// NodeBuild is a row of node_builds.
type NodeBuild struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	NodeWorkloadID         int64      `db:"node_workload_id" json:"node_workload_id"`
	NodeID                 *int64     `db:"node_id" json:"node_id"`
	NodeWorkloadRevisionID *int64     `db:"node_workload_revision_id" json:"node_workload_revision_id"`
	RequestedByUserID      *int64     `db:"requested_by_user_id" json:"requested_by_user_id"`
	SourceType             string     `db:"source_type" json:"source_type"`
	GitRepository          *string    `db:"git_repository" json:"git_repository"`
	GitBranch              *string    `db:"git_branch" json:"git_branch"`
	BaseDirectory          *string    `db:"base_directory" json:"base_directory"`
	DockerfileLocation     *string    `db:"dockerfile_location" json:"dockerfile_location"`
	CommitSha              *string    `db:"commit_sha" json:"commit_sha"`
	Image                  *string    `db:"image" json:"image"`
	ImageDigest            *string    `db:"image_digest" json:"image_digest"`
	Status                 string     `db:"status" json:"status"`
	Error                  *string    `db:"error" json:"error"`
	LogCursor              *string    `db:"log_cursor" json:"log_cursor"`
	StartedAt              *time.Time `db:"started_at" json:"started_at"`
	FinishedAt             *time.Time `db:"finished_at" json:"finished_at"`
	Dockerfile             *string    `db:"dockerfile" json:"dockerfile"`
	SkipDeploy             bool       `db:"skip_deploy" json:"skip_deploy"`
	Architecture           *string    `db:"architecture" json:"architecture"`
	IsWebhook              bool       `db:"is_webhook" json:"is_webhook"`
	IsWaiting              bool       `db:"is_waiting" json:"is_waiting"`
	NodeClusterID          *int64     `db:"node_cluster_id" json:"node_cluster_id"`
	BuilderQueuedAt        *time.Time `db:"builder_queued_at" json:"builder_queued_at"`
	NodeStackDeploymentID  *int64     `db:"node_stack_deployment_id" json:"node_stack_deployment_id"`
	FailoverSourceNodeID   *int64     `db:"failover_source_node_id" json:"failover_source_node_id"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeBuild) TableName() string  { return "node_builds" }
func (NodeBuild) RecordKind() string { return "node_build" }
