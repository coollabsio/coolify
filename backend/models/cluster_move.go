package models

import "time"

// ClusterMove is a row of cluster_moves.
type ClusterMove struct {
	ID                   int64      `db:"id" json:"id"`
	UUID                 string     `db:"uuid" json:"uuid"`
	TeamID               int64      `db:"team_id" json:"team_id"`
	SourceType           string     `db:"source_type" json:"source_type"`
	SourceID             int64      `db:"source_id" json:"source_id"`
	SourceUUID           string     `db:"source_uuid" json:"source_uuid"`
	SourceName           string     `db:"source_name" json:"source_name"`
	NodeWorkloadID       *int64     `db:"node_workload_id" json:"node_workload_id"`
	NodeClusterID        *int64     `db:"node_cluster_id" json:"node_cluster_id"`
	RequestedByID        *int64     `db:"requested_by_id" json:"requested_by_id"`
	Status               string     `db:"status" json:"status"`
	Step                 *string    `db:"step" json:"step"`
	Error                *string    `db:"error" json:"error"`
	V4FQDN               *string    `db:"v4_fqdn" json:"-"`
	LostSettings         *JSON      `db:"lost_settings" json:"lost_settings"`
	PausedV4Settings     *JSON      `db:"paused_v4_settings" json:"paused_v4_settings"`
	Log                  *string    `db:"log" json:"log"`
	CompletedAt          *time.Time `db:"completed_at" json:"completed_at"`
	PurgeAfter           *time.Time `db:"purge_after" json:"purge_after"`
	NodeStackID          *int64     `db:"node_stack_id" json:"node_stack_id"`
	V4Domains            *Secret    `db:"v4_domains" json:"-"`
	ForwardStartedAt     *time.Time `db:"forward_started_at" json:"forward_started_at"`
	ForwardEndedAt       *time.Time `db:"forward_ended_at" json:"forward_ended_at"`
	CertificatesExpireAt *time.Time `db:"certificates_expire_at" json:"certificates_expire_at"`
	DeletePostponedAt    *time.Time `db:"delete_postponed_at" json:"delete_postponed_at"`
	DeleteWarnedAt       *time.Time `db:"delete_warned_at" json:"delete_warned_at"`
	CertificateWarnedAt  *time.Time `db:"certificate_warned_at" json:"certificate_warned_at"`
	CreatedAt            *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt            *time.Time `db:"updated_at" json:"updated_at"`
}

func (ClusterMove) TableName() string  { return "cluster_moves" }
func (ClusterMove) RecordKind() string { return "cluster_move" }
