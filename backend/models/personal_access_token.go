package models

import "time"

// PersonalAccessToken is a row of personal_access_tokens.
type PersonalAccessToken struct {
	ID                              int64      `db:"id" json:"id"`
	TokenableType                   string     `db:"tokenable_type" json:"tokenable_type"`
	TokenableID                     int64      `db:"tokenable_id" json:"tokenable_id"`
	Name                            string     `db:"name" json:"name"`
	Token                           string     `db:"token" json:"-"`
	TeamID                          string     `db:"team_id" json:"team_id"`
	Abilities                       *JSON      `db:"abilities" json:"abilities"`
	LastUsedAt                      *time.Time `db:"last_used_at" json:"last_used_at"`
	ExpiresAt                       *time.Time `db:"expires_at" json:"expires_at"`
	CreatedAt                       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                       *time.Time `db:"updated_at" json:"updated_at"`
	APITokenExpirationWarningSentAt *time.Time `db:"api_token_expiration_warning_sent_at" json:"api_token_expiration_warning_sent_at"`
	Scopes                          *JSON      `db:"scopes" json:"scopes"`
	PausedAt                        *time.Time `db:"paused_at" json:"paused_at"`
	TrustedPublisherID              *int64     `db:"trusted_publisher_id" json:"trusted_publisher_id"`
}

func (PersonalAccessToken) TableName() string  { return "personal_access_tokens" }
func (PersonalAccessToken) RecordKind() string { return "personal_access_token" }
