package models

import "time"

// NodeVolume is a row of node_volumes.
type NodeVolume struct {
	ID             int64      `db:"id" json:"id"`
	UUID           string     `db:"uuid" json:"uuid"`
	TeamID         int64      `db:"team_id" json:"team_id"`
	NodeWorkloadID *int64     `db:"node_workload_id" json:"node_workload_id"`
	NodeID         *int64     `db:"node_id" json:"node_id"`
	Name           string     `db:"name" json:"name"`
	MountPath      *string    `db:"mount_path" json:"mount_path"`
	DetachedAt     *time.Time `db:"detached_at" json:"detached_at"`
	NodeStackID    *int64     `db:"node_stack_id" json:"node_stack_id"`
	CreatedAt      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeVolume) TableName() string  { return "node_volumes" }
func (NodeVolume) RecordKind() string { return "node_volume" }
