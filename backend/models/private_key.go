package models

import "time"

// PrivateKey is a row of private_keys.
type PrivateKey struct {
	ID           int64      `db:"id" json:"id"`
	UUID         string     `db:"uuid" json:"uuid"`
	Name         string     `db:"name" json:"name"`
	Description  *string    `db:"description" json:"description"`
	PrivateKey   Secret     `db:"private_key" json:"-"`
	IsGitRelated bool       `db:"is_git_related" json:"is_git_related"`
	TeamID       int64      `db:"team_id" json:"team_id"`
	CreatedAt    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at" json:"updated_at"`
	Fingerprint  *string    `db:"fingerprint" json:"fingerprint"`
}

func (PrivateKey) TableName() string  { return "private_keys" }
func (PrivateKey) RecordKind() string { return "private_key" }
