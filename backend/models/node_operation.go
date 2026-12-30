package models

import "time"

// NodeOperation is a row of node_operations.
type NodeOperation struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	NodeID                 int64      `db:"node_id" json:"node_id"`
	NodeWorkloadID         *int64     `db:"node_workload_id" json:"node_workload_id"`
	NodeWorkloadRevisionID *int64     `db:"node_workload_revision_id" json:"node_workload_revision_id"`
	RequestedByID          *int64     `db:"requested_by_id" json:"requested_by_id"`
	CommandType            string     `db:"command_type" json:"command_type"`
	IdempotencyKey         string     `db:"idempotency_key" json:"idempotency_key"`
	Status                 string     `db:"status" json:"status"`
	AttemptCount           int64      `db:"attempt_count" json:"attempt_count"`
	Request                JSON       `db:"request" json:"request"`
	Result                 *JSON      `db:"result" json:"result"`
	Error                  *string    `db:"error" json:"error"`
	DispatchedAt           *time.Time `db:"dispatched_at" json:"dispatched_at"`
	StartedAt              *time.Time `db:"started_at" json:"started_at"`
	CompletedAt            *time.Time `db:"completed_at" json:"completed_at"`
	NotificationGroup      *string    `db:"notification_group" json:"notification_group"`
	NotifiedAt             *time.Time `db:"notified_at" json:"notified_at"`
	NotificationGroupSize  *int64     `db:"notification_group_size" json:"notification_group_size"`
	SentRequest            *Secret    `db:"sent_request" json:"-"`
	PendingDeployment      *JSON      `db:"pending_deployment" json:"pending_deployment"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeOperation) TableName() string  { return "node_operations" }
func (NodeOperation) RecordKind() string { return "node_operation" }
