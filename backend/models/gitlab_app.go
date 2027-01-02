package models

// GitlabApp is a row of gitlab_apps.
type GitlabApp struct {
	GitSourceColumns
	AppID             *int64  `db:"app_id" json:"app_id"`
	AppSecret         *Secret `db:"app_secret" json:"-"`
	OAuthID           *int64  `db:"oauth_id" json:"oauth_id"`
	GroupName         *string `db:"group_name" json:"group_name"`
	PublicKey         *string `db:"public_key" json:"public_key"`
	WebhookToken      *string `db:"webhook_token" json:"-"`
	DeployKeyID       *int64  `db:"deploy_key_id" json:"deploy_key_id"`
	AccessToken       *Secret `db:"access_token" json:"-"`
	RefreshToken      *Secret `db:"refresh_token" json:"-"`
	ExpiresAt         *int64  `db:"expires_at" json:"expires_at"`
	CloneAccessToken  *Secret `db:"clone_access_token" json:"-"`
	CloneRefreshToken *Secret `db:"clone_refresh_token" json:"-"`
	CloneExpiresAt    *int64  `db:"clone_expires_at" json:"clone_expires_at"`
	RedirectUri       *string `db:"redirect_uri" json:"redirect_uri"`
}

func (GitlabApp) TableName() string  { return "gitlab_apps" }
func (GitlabApp) RecordKind() string { return "gitlab_app" }
