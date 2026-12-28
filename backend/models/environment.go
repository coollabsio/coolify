package models

import "time"

// Environment is a row of environments.
type Environment struct {
	ID              int64      `db:"id" json:"id"`
	Name            string     `db:"name" json:"name"`
	ProjectID       int64      `db:"project_id" json:"project_id"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
	Description     *string    `db:"description" json:"description"`
	UUID            string     `db:"uuid" json:"uuid"`
	CanvasPositions *JSON      `db:"canvas_positions" json:"canvas_positions"`
}

func (Environment) TableName() string  { return "environments" }
func (Environment) RecordKind() string { return "environment" }
