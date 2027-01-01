package models

import "time"

// ProjectSetting is a row of project_settings.
type ProjectSetting struct {
	ID        int64      `db:"id" json:"id"`
	ProjectID int64      `db:"project_id" json:"project_id"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
}

func (ProjectSetting) TableName() string  { return "project_settings" }
func (ProjectSetting) RecordKind() string { return "project_setting" }
