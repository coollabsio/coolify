package models

import "time"

// TrustedPublisher is a row of trusted_publishers.
type TrustedPublisher struct {
	ID              int64      `db:"id" json:"id"`
	UUID            string     `db:"uuid" json:"uuid"`
	UserID          int64      `db:"user_id" json:"user_id"`
	TeamID          int64      `db:"team_id" json:"team_id"`
	Name            string     `db:"name" json:"name"`
	Issuer          string     `db:"issuer" json:"issuer"`
	Audience        string     `db:"audience" json:"audience"`
	Subject         string     `db:"subject" json:"subject"`
	Claims          *JSON      `db:"claims" json:"claims"`
	Abilities       JSON       `db:"abilities" json:"abilities"`
	Scopes          *JSON      `db:"scopes" json:"scopes"`
	TokenTTLMinutes int64      `db:"token_ttl_minutes" json:"token_ttl_minutes"`
	LastUsedAt      *time.Time `db:"last_used_at" json:"last_used_at"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
}

func (TrustedPublisher) TableName() string  { return "trusted_publishers" }
func (TrustedPublisher) RecordKind() string { return "trusted_publisher" }
