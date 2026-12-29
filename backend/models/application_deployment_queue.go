package models

import "time"

// ApplicationDeploymentQueue is a row of application_deployment_queues.
type ApplicationDeploymentQueue struct {
	ID                     int64      `db:"id" json:"id"`
	ApplicationID          string     `db:"application_id" json:"application_id"`
	DeploymentUUID         string     `db:"deployment_uuid" json:"deployment_uuid"`
	PullRequestID          int64      `db:"pull_request_id" json:"pull_request_id"`
	ForceRebuild           bool       `db:"force_rebuild" json:"force_rebuild"`
	Commit                 string     `db:"commit" json:"commit"`
	Status                 string     `db:"status" json:"status"`
	IsWebhook              bool       `db:"is_webhook" json:"is_webhook"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
	Logs                   *string    `db:"logs" json:"-"`
	CurrentProcessID       *string    `db:"current_process_id" json:"current_process_id"`
	RestartOnly            bool       `db:"restart_only" json:"restart_only"`
	GitType                *string    `db:"git_type" json:"git_type"`
	ServerID               *int64     `db:"server_id" json:"server_id"`
	ApplicationName        *string    `db:"application_name" json:"application_name"`
	ServerName             *string    `db:"server_name" json:"server_name"`
	DeploymentURL          *string    `db:"deployment_url" json:"deployment_url"`
	DestinationID          *string    `db:"destination_id" json:"destination_id"`
	OnlyThisServer         bool       `db:"only_this_server" json:"only_this_server"`
	Rollback               bool       `db:"rollback" json:"rollback"`
	CommitMessage          *string    `db:"commit_message" json:"commit_message"`
	IsAPI                  bool       `db:"is_api" json:"is_api"`
	BuildServerID          *int64     `db:"build_server_id" json:"build_server_id"`
	HorizonJobID           *string    `db:"horizon_job_id" json:"horizon_job_id"`
	HorizonJobWorker       *string    `db:"horizon_job_worker" json:"horizon_job_worker"`
	FinishedAt             *time.Time `db:"finished_at" json:"finished_at"`
	DockerRegistryImageTag *string    `db:"docker_registry_image_tag" json:"docker_registry_image_tag"`
	ConfigurationHash      *string    `db:"configuration_hash" json:"configuration_hash"`
	ConfigurationSnapshot  *Secret    `db:"configuration_snapshot" json:"-"`
	ConfigurationDiff      *Secret    `db:"configuration_diff" json:"-"`
	ParentDeploymentUUID   *string    `db:"parent_deployment_uuid" json:"parent_deployment_uuid"`
	ScanGateResult         *JSON      `db:"scan_gate_result" json:"scan_gate_result"`
	ScanGateBypassedBy     *int64     `db:"scan_gate_bypassed_by" json:"scan_gate_bypassed_by"`
	DeployStartedAt        *time.Time `db:"deploy_started_at" json:"deploy_started_at"`
	IsMCP                  bool       `db:"is_mcp" json:"is_mcp"`
	GitHubDeploymentID     *int64     `db:"github_deployment_id" json:"github_deployment_id"`
	GitHubDeploymentState  *string    `db:"github_deployment_state" json:"github_deployment_state"`
}

func (ApplicationDeploymentQueue) TableName() string  { return "application_deployment_queues" }
func (ApplicationDeploymentQueue) RecordKind() string { return "application_deployment_queue" }
