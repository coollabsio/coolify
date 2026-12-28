package models

import "time"

// ImageSbom is a row of image_sboms.
type ImageSbom struct {
	ID                int64     `db:"id" json:"id"`
	ServerID          int64     `db:"server_id" json:"server_id"`
	ImageID           string    `db:"image_id" json:"image_id"`
	Platform          string    `db:"platform" json:"platform"`
	Packages          JSON      `db:"packages" json:"packages"`
	PackagesTruncated bool      `db:"packages_truncated" json:"packages_truncated"`
	LastUsedAt        time.Time `db:"last_used_at" json:"last_used_at"`
}

func (ImageSbom) TableName() string  { return "image_sboms" }
func (ImageSbom) RecordKind() string { return "image_sbom" }
