package models

import "time"

// NodeStack is a row of node_stacks.
type NodeStack struct {
	ID                       int64      `db:"id" json:"id"`
	UUID                     string     `db:"uuid" json:"uuid"`
	TeamID                   int64      `db:"team_id" json:"team_id"`
	ProjectID                *int64     `db:"project_id" json:"project_id"`
	EnvironmentID            *int64     `db:"environment_id" json:"environment_id"`
	NodeClusterID            int64      `db:"node_cluster_id" json:"node_cluster_id"`
	Name                     string     `db:"name" json:"name"`
	DNSLabel                 string     `db:"dns_label" json:"dns_label"`
	Template                 *string    `db:"template" json:"template"`
	ComposeRaw               string     `db:"compose_raw" json:"compose_raw"`
	ComposeParsed            JSON       `db:"compose_parsed" json:"compose_parsed"`
	Variables                *Secret    `db:"variables" json:"-"`
	DeployStatus             *string    `db:"deploy_status" json:"deploy_status"`
	DeployError              *string    `db:"deploy_error" json:"deploy_error"`
	GitRepository            *string    `db:"git_repository" json:"git_repository"`
	GitBranch                *string    `db:"git_branch" json:"git_branch"`
	GitHubAppID              *int64     `db:"github_app_id" json:"github_app_id"`
	PrivateKeyID             *int64     `db:"private_key_id" json:"private_key_id"`
	BaseDirectory            *string    `db:"base_directory" json:"base_directory"`
	ComposeLocation          *string    `db:"compose_location" json:"compose_location"`
	CommitSha                *string    `db:"commit_sha" json:"commit_sha"`
	ComposeChanges           *JSON      `db:"compose_changes" json:"compose_changes"`
	DeployNotifiedAt         *time.Time `db:"deploy_notified_at" json:"deploy_notified_at"`
	ComposeMappingVersion    *int64     `db:"compose_mapping_version" json:"compose_mapping_version"`
	IsGitSubmodulesEnabled   bool       `db:"is_git_submodules_enabled" json:"is_git_submodules_enabled"`
	IsGitLfsEnabled          bool       `db:"is_git_lfs_enabled" json:"is_git_lfs_enabled"`
	IsGitShallowCloneEnabled bool       `db:"is_git_shallow_clone_enabled" json:"is_git_shallow_clone_enabled"`
	IsFailoverEnabled        bool       `db:"is_failover_enabled" json:"is_failover_enabled"`
	GitLabAppID              *int64     `db:"gitlab_app_id" json:"gitlab_app_id"`
	GiteaAppID               *int64     `db:"gitea_app_id" json:"gitea_app_id"`
	PendingCommitSha         *string    `db:"pending_commit_sha" json:"pending_commit_sha"`
	GitSSHKnownHosts         *string    `db:"git_ssh_known_hosts" json:"git_ssh_known_hosts"`
	CreatedAt                *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeStack) TableName() string  { return "node_stacks" }
func (NodeStack) RecordKind() string { return "node_stack" }
