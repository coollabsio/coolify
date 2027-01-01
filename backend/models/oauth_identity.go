package models

import "time"

// OauthIdentity is a row of oauth_identities.
type OauthIdentity struct {
	ID             int64      `db:"id" json:"id"`
	UserID         int64      `db:"user_id" json:"user_id"`
	Provider       string     `db:"provider" json:"provider"`
	Issuer         string     `db:"issuer" json:"issuer"`
	ProviderUserID string     `db:"provider_user_id" json:"provider_user_id"`
	Email          *string    `db:"email" json:"email"`
	RawClaims      *JSON      `db:"raw_claims" json:"raw_claims"`
	LastLoginAt    *time.Time `db:"last_login_at" json:"last_login_at"`
	CreatedAt      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at" json:"updated_at"`
}

func (OauthIdentity) TableName() string  { return "oauth_identities" }
func (OauthIdentity) RecordKind() string { return "oauth_identity" }
