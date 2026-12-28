package models

import "time"

// ApplicationPreview is a row of application_previews.
type ApplicationPreview struct {
	ID                        int64      `db:"id" json:"id"`
	UUID                      string     `db:"uuid" json:"uuid"`
	PullRequestID             int64      `db:"pull_request_id" json:"pull_request_id"`
	PullRequestHTMLURL        string     `db:"pull_request_html_url" json:"pull_request_html_url"`
	PullRequestIssueCommentID *string    `db:"pull_request_issue_comment_id" json:"pull_request_issue_comment_id"`
	FQDN                      *string    `db:"fqdn" json:"fqdn"`
	Status                    string     `db:"status" json:"status"`
	ApplicationID             int64      `db:"application_id" json:"application_id"`
	CreatedAt                 *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                 *time.Time `db:"updated_at" json:"updated_at"`
	GitType                   *string    `db:"git_type" json:"git_type"`
	DockerComposeDomains      *string    `db:"docker_compose_domains" json:"docker_compose_domains"`
	LastOnlineAt              time.Time  `db:"last_online_at" json:"last_online_at"`
	DeletedAt                 *time.Time `db:"deleted_at" json:"deleted_at"`
	DockerRegistryImageTag    *string    `db:"docker_registry_image_tag" json:"docker_registry_image_tag"`
	DomainDNSStatuses         *JSON      `db:"domain_dns_statuses" json:"domain_dns_statuses"`
	RestartCount              int64      `db:"restart_count" json:"restart_count"`
	MaxRestartCount           int64      `db:"max_restart_count" json:"max_restart_count"`
	RestartLimitReached       bool       `db:"restart_limit_reached" json:"restart_limit_reached"`
	LastRestartAt             *time.Time `db:"last_restart_at" json:"last_restart_at"`
	LastRestartType           *string    `db:"last_restart_type" json:"last_restart_type"`
	DomainPortOverrides       *JSON      `db:"domain_port_overrides" json:"-"`
	KeepsProductionValues     bool       `db:"keeps_production_values" json:"keeps_production_values"`
	IsForkPullRequest         *bool      `db:"is_fork_pull_request" json:"is_fork_pull_request"`
	PendingApprovalCommit     *string    `db:"pending_approval_commit" json:"pending_approval_commit"`
	ApprovedCommit            *string    `db:"approved_commit" json:"approved_commit"`
	ApprovedAt                *time.Time `db:"approved_at" json:"approved_at"`
	IsSameRepository          bool       `db:"is_same_repository" json:"is_same_repository"`
}

func (ApplicationPreview) TableName() string  { return "application_previews" }
func (ApplicationPreview) RecordKind() string { return "application_preview" }
func (ApplicationPreview) softDeletes()       {}
