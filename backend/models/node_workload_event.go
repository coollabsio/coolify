package models

import "time"

// NodeWorkloadEvent is a row of node_workload_events.
type NodeWorkloadEvent struct {
	ID                     int64      `db:"id" json:"id"`
	NodeID                 int64      `db:"node_id" json:"node_id"`
	NodeWorkloadID         int64      `db:"node_workload_id" json:"node_workload_id"`
	NodeWorkloadRevisionID *int64     `db:"node_workload_revision_id" json:"node_workload_revision_id"`
	EventID                string     `db:"event_id" json:"event_id"`
	Status                 string     `db:"status" json:"status"`
	Reason                 *string    `db:"reason" json:"reason"`
	ObservedAt             time.Time  `db:"observed_at" json:"observed_at"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeWorkloadEvent) TableName() string  { return "node_workload_events" }
func (NodeWorkloadEvent) RecordKind() string { return "node_workload_event" }
