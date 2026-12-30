package models

import "time"

// RegistryCredential is a row of registry_credentials.
type RegistryCredential struct {
	ID        int64      `db:"id" json:"id"`
	UUID      string     `db:"uuid" json:"uuid"`
	TeamID    int64      `db:"team_id" json:"team_id"`
	Name      string     `db:"name" json:"name"`
	Registry  string     `db:"registry" json:"registry"`
	Username  string     `db:"username" json:"username"`
	Password  Secret     `db:"password" json:"-"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
}

func (RegistryCredential) TableName() string  { return "registry_credentials" }
func (RegistryCredential) RecordKind() string { return "registry_credential" }
