package models

import "time"

// Project is a row of projects.
type Project struct {
	ID              int64      `db:"id" json:"id"`
	UUID            string     `db:"uuid" json:"uuid"`
	Name            string     `db:"name" json:"name"`
	Description     *string    `db:"description" json:"description"`
	TeamID          int64      `db:"team_id" json:"team_id"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
	IconPath        *string    `db:"icon_path" json:"icon_path"`
	IconStorageType *string    `db:"icon_storage_type" json:"icon_storage_type"`
	IconS3StorageID *int64     `db:"icon_s3_storage_id" json:"icon_s3_storage_id"`
	CanvasPosition  *JSON      `db:"canvas_position" json:"canvas_position"`
}

func (Project) TableName() string  { return "projects" }
func (Project) RecordKind() string { return "project" }
