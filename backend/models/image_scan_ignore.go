package models

import "time"

// ImageScanIgnore is a row of image_scan_ignores.
type ImageScanIgnore struct {
	ID              int64      `db:"id" json:"id"`
	UUID            string     `db:"uuid" json:"uuid"`
	TeamID          int64      `db:"team_id" json:"team_id"`
	ResourceType    *string    `db:"resource_type" json:"resource_type"`
	ResourceID      *int64     `db:"resource_id" json:"resource_id"`
	VulnerabilityID *string    `db:"vulnerability_id" json:"vulnerability_id"`
	Package         *string    `db:"package" json:"package"`
	Reason          string     `db:"reason" json:"reason"`
	ExpiresAt       *time.Time `db:"expires_at" json:"expires_at"`
	CreatedBy       *int64     `db:"created_by" json:"created_by"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
}

func (ImageScanIgnore) TableName() string  { return "image_scan_ignores" }
func (ImageScanIgnore) RecordKind() string { return "image_scan_ignore" }
