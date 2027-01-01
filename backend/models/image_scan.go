package models

import "time"

// ImageScan is a row of image_scans.
type ImageScan struct {
	ID                int64      `db:"id" json:"id"`
	UUID              string     `db:"uuid" json:"uuid"`
	ServerID          int64      `db:"server_id" json:"server_id"`
	ImageSBOMID       *int64     `db:"image_sbom_id" json:"image_sbom_id"`
	ImageID           string     `db:"image_id" json:"image_id"`
	RepoDigest        *string    `db:"repo_digest" json:"repo_digest"`
	ResourceType      string     `db:"resource_type" json:"resource_type"`
	ResourceID        int64      `db:"resource_id" json:"resource_id"`
	ImageRef          string     `db:"image_ref" json:"image_ref"`
	DeploymentQueueID *int64     `db:"deployment_queue_id" json:"deployment_queue_id"`
	Status            string     `db:"status" json:"status"`
	ErrorCode         *string    `db:"error_code" json:"error_code"`
	ErrorContext      *JSON      `db:"error_context" json:"error_context"`
	Summary           *JSON      `db:"summary" json:"summary"`
	Findings          *JSON      `db:"findings" json:"findings"`
	Candidates        *JSON      `db:"candidates" json:"candidates"`
	BaseImageRef      *string    `db:"base_image_ref" json:"base_image_ref"`
	BuildsImage       bool       `db:"builds_image" json:"builds_image"`
	IsBaseline        bool       `db:"is_baseline" json:"is_baseline"`
	GrypeDBBuiltAt    *time.Time `db:"grype_db_built_at" json:"grype_db_built_at"`
	ScannedAt         *time.Time `db:"scanned_at" json:"scanned_at"`
	CreatedAt         *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt         *time.Time `db:"updated_at" json:"updated_at"`
}

func (ImageScan) TableName() string  { return "image_scans" }
func (ImageScan) RecordKind() string { return "image_scan" }
