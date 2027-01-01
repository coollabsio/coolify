package models

import "time"

// NodeWorkloadRevision is a row of node_workload_revisions.
type NodeWorkloadRevision struct {
	ID                int64      `db:"id" json:"id"`
	UUID              string     `db:"uuid" json:"uuid"`
	NodeWorkloadID    int64      `db:"node_workload_id" json:"node_workload_id"`
	ConfigurationHash string     `db:"configuration_hash" json:"configuration_hash"`
	Image             *string    `db:"image" json:"image"`
	Configuration     Secret     `db:"configuration" json:"-"`
	Environment       *Secret    `db:"environment" json:"-"`
	Secrets           *Secret    `db:"secrets" json:"-"`
	FileContents      *Secret    `db:"file_contents" json:"-"`
	CreatedAt         *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt         *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeWorkloadRevision) TableName() string  { return "node_workload_revisions" }
func (NodeWorkloadRevision) RecordKind() string { return "node_workload_revision" }
