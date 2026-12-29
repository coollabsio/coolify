package models

import "time"

// SharedEnvironmentVariable is a row of shared_environment_variables.
type SharedEnvironmentVariable struct {
	ID            int64      `db:"id" json:"id"`
	Key           string     `db:"key" json:"key"`
	Value         Secret     `db:"value" json:"-"`
	IsShownOnce   bool       `db:"is_shown_once" json:"is_shown_once"`
	Type          string     `db:"type" json:"type"`
	TeamID        int64      `db:"team_id" json:"team_id"`
	ProjectID     *int64     `db:"project_id" json:"project_id"`
	EnvironmentID *int64     `db:"environment_id" json:"environment_id"`
	CreatedAt     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     *time.Time `db:"updated_at" json:"updated_at"`
	IsMultiline   bool       `db:"is_multiline" json:"is_multiline"`
	Version       string     `db:"version" json:"version"`
	IsLiteral     bool       `db:"is_literal" json:"is_literal"`
	Comment       *string    `db:"comment" json:"comment"`
	ServerID      *int64     `db:"server_id" json:"server_id"`
}

func (SharedEnvironmentVariable) TableName() string  { return "shared_environment_variables" }
func (SharedEnvironmentVariable) RecordKind() string { return "shared_environment_variable" }
