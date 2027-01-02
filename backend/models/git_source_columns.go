package models

import "time"

// GitSourceColumns are the columns that the Git Apps share.
type GitSourceColumns struct {
	ID           int64      `db:"id" json:"id"`
	UUID         string     `db:"uuid" json:"uuid"`
	Name         string     `db:"name" json:"name"`
	Organization *string    `db:"organization" json:"organization"`
	APIURL       string     `db:"api_url" json:"api_url"`
	HTMLURL      string     `db:"html_url" json:"html_url"`
	CustomPort   int64      `db:"custom_port" json:"custom_port"`
	CustomUser   string     `db:"custom_user" json:"custom_user"`
	IsSystemWide bool       `db:"is_system_wide" json:"is_system_wide"`
	IsPublic     bool       `db:"is_public" json:"is_public"`
	ClientID     *string    `db:"client_id" json:"client_id"`
	ClientSecret *Secret    `db:"client_secret" json:"-"`
	PrivateKeyID *int64     `db:"private_key_id" json:"private_key_id"`
	TeamID       int64      `db:"team_id" json:"team_id"`
	CreatedAt    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at" json:"updated_at"`
}
