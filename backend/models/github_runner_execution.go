package models

import "time"

// GithubRunnerExecution is a row of github_runner_executions.
type GithubRunnerExecution struct {
	ID                   int64      `db:"id" json:"id"`
	UUID                 string     `db:"uuid" json:"uuid"`
	GitHubAppID          int64      `db:"github_app_id" json:"github_app_id"`
	GitHubRunnerConfigID *int64     `db:"github_runner_config_id" json:"github_runner_config_id"`
	ServerID             *int64     `db:"server_id" json:"server_id"`
	Status               string     `db:"status" json:"status"`
	TriggerWorkflowJobID int64      `db:"trigger_workflow_job_id" json:"trigger_workflow_job_id"`
	WorkflowJobID        *int64     `db:"workflow_job_id" json:"workflow_job_id"`
	WorkflowJobHTMLURL   *string    `db:"workflow_job_html_url" json:"workflow_job_html_url"`
	WorkflowName         *string    `db:"workflow_name" json:"workflow_name"`
	JobName              *string    `db:"job_name" json:"job_name"`
	RepositoryFullName   *string    `db:"repository_full_name" json:"repository_full_name"`
	Labels               *JSON      `db:"labels" json:"labels"`
	RunnerName           *string    `db:"runner_name" json:"runner_name"`
	RunnerID             *int64     `db:"runner_id" json:"runner_id"`
	Conclusion           *string    `db:"conclusion" json:"conclusion"`
	ErrorMessage         *string    `db:"error_message" json:"error_message"`
	ProvisionAttempts    int64      `db:"provision_attempts" json:"provision_attempts"`
	QueuedAt             *time.Time `db:"queued_at" json:"queued_at"`
	ReadyAt              *time.Time `db:"ready_at" json:"ready_at"`
	StartedAt            *time.Time `db:"started_at" json:"started_at"`
	CompletedAt          *time.Time `db:"completed_at" json:"completed_at"`
	CreatedAt            *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt            *time.Time `db:"updated_at" json:"updated_at"`
	IsPullRequest        bool       `db:"is_pull_request" json:"is_pull_request"`
}

func (GithubRunnerExecution) TableName() string  { return "github_runner_executions" }
func (GithubRunnerExecution) RecordKind() string { return "github_runner_execution" }
