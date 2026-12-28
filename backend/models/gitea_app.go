package models

// GiteaApp is a row of gitea_apps.
type GiteaApp struct {
	GitSourceColumns
	AccessToken   *Secret `db:"access_token" json:"-"`
	RefreshToken  *Secret `db:"refresh_token" json:"-"`
	ExpiresAt     *int64  `db:"expires_at" json:"expires_at"`
	RedirectUri   *string `db:"redirect_uri" json:"redirect_uri"`
	WebhookSecret *Secret `db:"webhook_secret" json:"-"`
}

func (GiteaApp) TableName() string  { return "gitea_apps" }
func (GiteaApp) RecordKind() string { return "gitea_app" }
