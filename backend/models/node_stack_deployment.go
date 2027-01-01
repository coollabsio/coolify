package models

import "time"

// NodeStackDeployment is a row of node_stack_deployments.
type NodeStackDeployment struct {
	ID            int64      `db:"id" json:"id"`
	UUID          string     `db:"uuid" json:"uuid"`
	NodeStackID   int64      `db:"node_stack_id" json:"node_stack_id"`
	RequestedByID *int64     `db:"requested_by_id" json:"requested_by_id"`
	Status        string     `db:"status" json:"status"`
	CommitSha     *string    `db:"commit_sha" json:"commit_sha"`
	Error         *string    `db:"error" json:"error"`
	FinishedAt    *time.Time `db:"finished_at" json:"finished_at"`
	IsPush        bool       `db:"is_push" json:"is_push"`
	CreatedAt     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeStackDeployment) TableName() string  { return "node_stack_deployments" }
func (NodeStackDeployment) RecordKind() string { return "node_stack_deployment" }
