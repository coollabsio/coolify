package models

import "time"

// OauthSetting is a row of oauth_settings.
type OauthSetting struct {
	ID                   int64      `db:"id" json:"id"`
	Provider             string     `db:"provider" json:"provider"`
	Enabled              bool       `db:"enabled" json:"enabled"`
	ClientID             *string    `db:"client_id" json:"client_id"`
	ClientSecret         *string    `db:"client_secret" json:"-"`
	RedirectUri          *string    `db:"redirect_uri" json:"redirect_uri"`
	Tenant               *string    `db:"tenant" json:"tenant"`
	CreatedAt            *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt            *time.Time `db:"updated_at" json:"updated_at"`
	BaseURL              *string    `db:"base_url" json:"base_url"`
	CustomLabel          *string    `db:"custom_label" json:"custom_label"`
	Scopes               *string    `db:"scopes" json:"scopes"`
	AllowRegistration    bool       `db:"allow_registration" json:"allow_registration"`
	RequireEmailVerified bool       `db:"require_email_verified" json:"require_email_verified"`
	UsePkce              bool       `db:"use_pkce" json:"use_pkce"`
	ClockSkewSeconds     int64      `db:"clock_skew_seconds" json:"clock_skew_seconds"`
	AutoJoinRootTeam     bool       `db:"auto_join_root_team" json:"auto_join_root_team"`
}

func (OauthSetting) TableName() string  { return "oauth_settings" }
func (OauthSetting) RecordKind() string { return "oauth_setting" }
