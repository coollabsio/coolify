package models

import "time"

// NodeWorkloadSetEntry is a row of node_workload_set_entries.
type NodeWorkloadSetEntry struct {
	ID                     int64      `db:"id" json:"id"`
	NodeID                 int64      `db:"node_id" json:"node_id"`
	NodeWorkloadID         int64      `db:"node_workload_id" json:"node_workload_id"`
	NodeWorkloadRevisionID int64      `db:"node_workload_revision_id" json:"node_workload_revision_id"`
	NodeOperationID        *int64     `db:"node_operation_id" json:"node_operation_id"`
	DesiredState           string     `db:"desired_state" json:"desired_state"`
	ContainerSlot          string     `db:"container_slot" json:"container_slot"`
	ReplacesSlot           *string    `db:"replaces_slot" json:"replaces_slot"`
	NetworkRevision        int64      `db:"network_revision" json:"network_revision"`
	PullPolicy             string     `db:"pull_policy" json:"pull_policy"`
	Redeploy               bool       `db:"redeploy" json:"redeploy"`
	EntryHash              *string    `db:"entry_hash" json:"entry_hash"`
	Status                 *string    `db:"status" json:"status"`
	StatusReason           *string    `db:"status_reason" json:"status_reason"`
	StatusAt               *time.Time `db:"status_at" json:"status_at"`
	Instance               int64      `db:"instance" json:"instance"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeWorkloadSetEntry) TableName() string  { return "node_workload_set_entries" }
func (NodeWorkloadSetEntry) RecordKind() string { return "node_workload_set_entry" }
