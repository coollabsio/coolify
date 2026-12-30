package models

import "time"

// NodeVolumeMount is a row of node_volume_mounts.
type NodeVolumeMount struct {
	ID             int64      `db:"id" json:"id"`
	NodeVolumeID   int64      `db:"node_volume_id" json:"node_volume_id"`
	NodeWorkloadID int64      `db:"node_workload_id" json:"node_workload_id"`
	MountPath      string     `db:"mount_path" json:"mount_path"`
	ReadOnly       bool       `db:"read_only" json:"read_only"`
	CreatedAt      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeVolumeMount) TableName() string  { return "node_volume_mounts" }
func (NodeVolumeMount) RecordKind() string { return "node_volume_mount" }
