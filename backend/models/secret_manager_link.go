package models

import "time"

// SecretManagerLink is a row of secret_manager_links.
type SecretManagerLink struct {
	ID                 int64      `db:"id" json:"id"`
	UUID               string     `db:"uuid" json:"uuid"`
	ResourceableType   string     `db:"resourceable_type" json:"resourceable_type"`
	ResourceableID     int64      `db:"resourceable_id" json:"resourceable_id"`
	IntegrationTokenID int64      `db:"integration_token_id" json:"integration_token_id"`
	Settings           *JSON      `db:"settings" json:"settings"`
	CreatedAt          *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at" json:"updated_at"`
	Name               string     `db:"name" json:"name"`
}

func (SecretManagerLink) TableName() string  { return "secret_manager_links" }
func (SecretManagerLink) RecordKind() string { return "secret_manager_link" }
