package models

import "time"

// NodeCluster is a row of node_clusters.
type NodeCluster struct {
	ID                         int64      `db:"id" json:"id"`
	UUID                       string     `db:"uuid" json:"uuid"`
	TeamID                     int64      `db:"team_id" json:"team_id"`
	CreatedByUserID            *int64     `db:"created_by_user_id" json:"created_by_user_id"`
	Name                       string     `db:"name" json:"name"`
	Description                *string    `db:"description" json:"description"`
	CIDR                       string     `db:"cidr" json:"cidr"`
	WireGuardInterface         string     `db:"wireguard_interface" json:"wireguard_interface"`
	WireGuardPort              int64      `db:"wireguard_port" json:"wireguard_port"`
	DesiredRevision            int64      `db:"desired_revision" json:"desired_revision"`
	NetworkStatus              string     `db:"network_status" json:"network_status"`
	LastReconciledAt           *time.Time `db:"last_reconciled_at" json:"last_reconciled_at"`
	CPUPressureThreshold       int64      `db:"cpu_pressure_threshold" json:"cpu_pressure_threshold"`
	MemoryPressureThreshold    int64      `db:"memory_pressure_threshold" json:"memory_pressure_threshold"`
	DiskPressureThreshold      int64      `db:"disk_pressure_threshold" json:"disk_pressure_threshold"`
	ResourceStaleAfterMinutes  int64      `db:"resource_stale_after_minutes" json:"resource_stale_after_minutes"`
	NetworkUnhealthyNotifiedAt *time.Time `db:"network_unhealthy_notified_at" json:"network_unhealthy_notified_at"`
	IngressTLSKey              *Secret    `db:"ingress_tls_key" json:"-"`
	IngressTLSIssuerNodeID     *int64     `db:"ingress_tls_issuer_node_id" json:"ingress_tls_issuer_node_id"`
	ImageStorage               *string    `db:"image_storage" json:"image_storage"`
	ImageRepository            *string    `db:"image_repository" json:"image_repository"`
	ImageRegistryCredentialID  *int64     `db:"image_registry_credential_id" json:"image_registry_credential_id"`
	IngressTLSPreviousKey      *Secret    `db:"ingress_tls_previous_key" json:"-"`
	FailoverDelaySeconds       int64      `db:"failover_delay_seconds" json:"failover_delay_seconds"`
	IsFailoverPaused           bool       `db:"is_failover_paused" json:"is_failover_paused"`
	CreatedAt                  *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                  *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeCluster) TableName() string  { return "node_clusters" }
func (NodeCluster) RecordKind() string { return "node_cluster" }
