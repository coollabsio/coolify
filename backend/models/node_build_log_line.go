package models

import "time"

// NodeBuildLogLine is a row of node_build_log_lines.
type NodeBuildLogLine struct {
	ID          int64     `db:"id" json:"id"`
	NodeBuildID int64     `db:"node_build_id" json:"node_build_id"`
	LoggedAt    time.Time `db:"logged_at" json:"logged_at"`
	Line        string    `db:"line" json:"line"`
}

func (NodeBuildLogLine) TableName() string  { return "node_build_log_lines" }
func (NodeBuildLogLine) RecordKind() string { return "node_build_log_line" }
