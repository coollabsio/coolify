package models

import "time"

// CloudInitScript is a row of cloud_init_scripts.
type CloudInitScript struct {
	ID        int64      `db:"id" json:"id"`
	TeamID    int64      `db:"team_id" json:"team_id"`
	Name      string     `db:"name" json:"name"`
	Script    Secret     `db:"script" json:"-"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
	UUID      *string    `db:"uuid" json:"uuid"`
}

func (CloudInitScript) TableName() string  { return "cloud_init_scripts" }
func (CloudInitScript) RecordKind() string { return "cloud_init_script" }
