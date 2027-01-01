package models

import "time"

// NodeVolumeCopy is a row of node_volume_copies.
type NodeVolumeCopy struct {
	ID                 int64      `db:"id" json:"id"`
	UUID               string     `db:"uuid" json:"uuid"`
	NodeVolumeID       int64      `db:"node_volume_id" json:"node_volume_id"`
	NodeID             int64      `db:"node_id" json:"node_id"`
	State              string     `db:"state" json:"state"`
	DeleteAfter        *time.Time `db:"delete_after" json:"delete_after"`
	PodmanName         *string    `db:"podman_name" json:"podman_name"`
	KeptFromFailedMove bool       `db:"kept_from_failed_move" json:"kept_from_failed_move"`
	CreatedAt          *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeVolumeCopy) TableName() string  { return "node_volume_copies" }
func (NodeVolumeCopy) RecordKind() string { return "node_volume_copy" }
