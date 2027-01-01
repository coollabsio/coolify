package models

import "time"

// CloudProviderToken is a row of cloud_provider_tokens.
type CloudProviderToken struct {
	ID          int64      `db:"id" json:"id"`
	TeamID      int64      `db:"team_id" json:"team_id"`
	Provider    string     `db:"provider" json:"provider"`
	Token       Secret     `db:"token" json:"-"`
	Name        *string    `db:"name" json:"name"`
	CreatedAt   *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt   *time.Time `db:"updated_at" json:"updated_at"`
	UUID        string     `db:"uuid" json:"uuid"`
	Description *string    `db:"description" json:"description"`
}

func (CloudProviderToken) TableName() string  { return "cloud_provider_tokens" }
func (CloudProviderToken) RecordKind() string { return "cloud_provider_token" }
