package models

import "time"

// GithubRunnerConfig is a row of github_runner_configs.
type GithubRunnerConfig struct {
	ID                  int64      `db:"id" json:"id"`
	UUID                string     `db:"uuid" json:"uuid"`
	ServerID            int64      `db:"server_id" json:"server_id"`
	GitHubAppID         int64      `db:"github_app_id" json:"github_app_id"`
	Labels              JSON       `db:"labels" json:"labels"`
	IsEnabled           bool       `db:"is_enabled" json:"is_enabled"`
	IsDedicated         bool       `db:"is_dedicated" json:"is_dedicated"`
	MaxRunners          int64      `db:"max_runners" json:"max_runners"`
	DockerMode          string     `db:"docker_mode" json:"docker_mode"`
	RunnerImage         *string    `db:"runner_image" json:"runner_image"`
	CPULimit            *string    `db:"cpu_limit" json:"cpu_limit"`
	MemoryLimit         *string    `db:"memory_limit" json:"memory_limit"`
	CapacityWaitTimeout int64      `db:"capacity_wait_timeout" json:"capacity_wait_timeout"`
	IdleTimeout         int64      `db:"idle_timeout" json:"idle_timeout"`
	JobTimeout          int64      `db:"job_timeout" json:"job_timeout"`
	CreatedAt           *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt           *time.Time `db:"updated_at" json:"updated_at"`
	AllowPullRequests   bool       `db:"allow_pull_requests" json:"allow_pull_requests"`
}

func (GithubRunnerConfig) TableName() string  { return "github_runner_configs" }
func (GithubRunnerConfig) RecordKind() string { return "github_runner_config" }
