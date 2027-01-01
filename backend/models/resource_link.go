package models

import "time"

// ResourceLink is a row of resource_links.
type ResourceLink struct {
	ID            int64      `db:"id" json:"id"`
	UUID          string     `db:"uuid" json:"uuid"`
	EnvironmentID int64      `db:"environment_id" json:"environment_id"`
	SourceType    string     `db:"source_type" json:"source_type"`
	SourceID      int64      `db:"source_id" json:"source_id"`
	TargetType    string     `db:"target_type" json:"target_type"`
	TargetID      int64      `db:"target_id" json:"target_id"`
	Label         *string    `db:"label" json:"label"`
	CreatedBy     *int64     `db:"created_by" json:"created_by"`
	CreatedAt     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     *time.Time `db:"updated_at" json:"updated_at"`
}

func (ResourceLink) TableName() string  { return "resource_links" }
func (ResourceLink) RecordKind() string { return "resource_link" }
