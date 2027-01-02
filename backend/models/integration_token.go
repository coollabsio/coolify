package models

import "time"

// IntegrationToken is a row of integration_tokens.
type IntegrationToken struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	TeamID                 int64      `db:"team_id" json:"team_id"`
	Provider               string     `db:"provider" json:"provider"`
	Name                   string     `db:"name" json:"name"`
	Token                  Secret     `db:"token" json:"-"`
	Capabilities           JSON       `db:"capabilities" json:"capabilities"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
	Metadata               *JSON      `db:"metadata" json:"metadata"`
	RestrictToEnvironments bool       `db:"restrict_to_environments" json:"restrict_to_environments"`
}

func (IntegrationToken) TableName() string  { return "integration_tokens" }
func (IntegrationToken) RecordKind() string { return "integration_token" }
