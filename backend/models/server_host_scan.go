package models

import "time"

// ServerHostScan is a row of server_host_scans.
type ServerHostScan struct {
	ID                int64      `db:"id" json:"id"`
	ServerID          int64      `db:"server_id" json:"server_id"`
	ErrorCode         *string    `db:"error_code" json:"error_code"`
	ErrorContext      *JSON      `db:"error_context" json:"error_context"`
	Eol               *JSON      `db:"eol" json:"eol"`
	Summary           *JSON      `db:"summary" json:"summary"`
	Findings          *JSON      `db:"findings" json:"findings"`
	FindingsTruncated bool       `db:"findings_truncated" json:"findings_truncated"`
	GrypeDBBuiltAt    *time.Time `db:"grype_db_built_at" json:"grype_db_built_at"`
	ScannedAt         *time.Time `db:"scanned_at" json:"scanned_at"`
	CreatedAt         *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt         *time.Time `db:"updated_at" json:"updated_at"`
}

func (ServerHostScan) TableName() string  { return "server_host_scans" }
func (ServerHostScan) RecordKind() string { return "server_host_scan" }
