package models

import "time"

// NodeContainer is a row of node_containers.
type NodeContainer struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	NodeID                 int64      `db:"node_id" json:"node_id"`
	NodeWorkloadID         *int64     `db:"node_workload_id" json:"node_workload_id"`
	NodeWorkloadRevisionID *int64     `db:"node_workload_revision_id" json:"node_workload_revision_id"`
	RuntimeID              string     `db:"runtime_id" json:"runtime_id"`
	Name                   string     `db:"name" json:"name"`
	Image                  string     `db:"image" json:"image"`
	State                  string     `db:"state" json:"state"`
	HealthStatus           *string    `db:"health_status" json:"health_status"`
	RestartCount           *int64     `db:"restart_count" json:"restart_count"`
	Ports                  *JSON      `db:"ports" json:"ports"`
	Labels                 JSON       `db:"labels" json:"labels"`
	ManagementState        string     `db:"management_state" json:"management_state"`
	IsManaged              bool       `db:"is_managed" json:"is_managed"`
	RuntimeCreatedAt       *time.Time `db:"runtime_created_at" json:"runtime_created_at"`
	RuntimeStartedAt       *time.Time `db:"runtime_started_at" json:"runtime_started_at"`
	ObservedAt             time.Time  `db:"observed_at" json:"observed_at"`
	ExitCode               *int64     `db:"exit_code" json:"exit_code"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeContainer) TableName() string  { return "node_containers" }
func (NodeContainer) RecordKind() string { return "node_container" }
