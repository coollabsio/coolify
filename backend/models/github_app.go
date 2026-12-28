package models

// GithubApp is a row of github_apps.
type GithubApp struct {
	GitSourceColumns
	AppID                         *int64  `db:"app_id" json:"app_id"`
	InstallationID                *int64  `db:"installation_id" json:"installation_id"`
	WebhookSecret                 *Secret `db:"webhook_secret" json:"-"`
	Contents                      *string `db:"contents" json:"contents"`
	Metadata                      *string `db:"metadata" json:"metadata"`
	PullRequests                  *string `db:"pull_requests" json:"pull_requests"`
	Administration                *string `db:"administration" json:"administration"`
	OrganizationSelfHostedRunners *string `db:"organization_self_hosted_runners" json:"organization_self_hosted_runners"`
	Actions                       *string `db:"actions" json:"actions"`
	WebhookEvents                 *JSON   `db:"webhook_events" json:"webhook_events"`
	RunnerGroupID                 *int64  `db:"runner_group_id" json:"runner_group_id"`
	Deployments                   *string `db:"deployments" json:"deployments"`
	InstallationAccount           *string `db:"installation_account" json:"installation_account"`
}

func (GithubApp) TableName() string  { return "github_apps" }
func (GithubApp) RecordKind() string { return "github_app" }
