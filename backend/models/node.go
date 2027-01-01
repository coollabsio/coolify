package models

import "time"

// Node is a row of nodes.
type Node struct {
	ID                            int64      `db:"id" json:"id"`
	UUID                          string     `db:"uuid" json:"uuid"`
	TeamID                        int64      `db:"team_id" json:"team_id"`
	NodeClusterID                 *int64     `db:"node_cluster_id" json:"node_cluster_id"`
	PrivateKeyID                  int64      `db:"private_key_id" json:"private_key_id"`
	Name                          string     `db:"name" json:"name"`
	Description                   *string    `db:"description" json:"description"`
	Role                          string     `db:"role" json:"role"`
	IP                            string     `db:"ip" json:"ip"`
	Port                          int64      `db:"port" json:"port"`
	User                          string     `db:"user" json:"user"`
	WireGuardIP                   *string    `db:"wireguard_ip" json:"wireguard_ip"`
	WorkloadCIDR                  *string    `db:"workload_cidr" json:"workload_cidr"`
	WireGuardPublicKey            *string    `db:"wireguard_public_key" json:"wireguard_public_key"`
	WireGuardEndpoint             *string    `db:"wireguard_endpoint" json:"wireguard_endpoint"`
	NetworkAppliedRevision        *int64     `db:"network_applied_revision" json:"network_applied_revision"`
	NetworkObservedState          *JSON      `db:"network_observed_state" json:"network_observed_state"`
	WireGuardLastHandshakeAt      *time.Time `db:"wireguard_last_handshake_at" json:"wireguard_last_handshake_at"`
	CorrosionStatus               *string    `db:"corrosion_status" json:"corrosion_status"`
	CorrosionVersion              *string    `db:"corrosion_version" json:"corrosion_version"`
	SentinelToken                 *Secret    `db:"sentinel_token" json:"-"`
	SentinelURL                   *string    `db:"sentinel_url" json:"sentinel_url"`
	Metadata                      *JSON      `db:"metadata" json:"metadata"`
	IsReachable                   bool       `db:"is_reachable" json:"is_reachable"`
	IsUsable                      bool       `db:"is_usable" json:"is_usable"`
	ValidationLogs                *string    `db:"validation_logs" json:"validation_logs"`
	SentinelCapabilities          *JSON      `db:"sentinel_capabilities" json:"sentinel_capabilities"`
	SentinelVersion               *string    `db:"sentinel_version" json:"sentinel_version"`
	UnreachableSince              *time.Time `db:"unreachable_since" json:"unreachable_since"`
	UnreachableNotifiedAt         *time.Time `db:"unreachable_notified_at" json:"unreachable_notified_at"`
	NetworkStatus                 *string    `db:"network_status" json:"network_status"`
	NetworkError                  *string    `db:"network_error" json:"network_error"`
	NetworkAttempts               int64      `db:"network_attempts" json:"network_attempts"`
	NetworkNextAttemptAt          *time.Time `db:"network_next_attempt_at" json:"network_next_attempt_at"`
	NetworkPendingLeave           *JSON      `db:"network_pending_leave" json:"network_pending_leave"`
	FluxTrustBundleVersion        *int64     `db:"flux_trust_bundle_version" json:"flux_trust_bundle_version"`
	FluxTrustBundleAcknowledgedAt *time.Time `db:"flux_trust_bundle_acknowledged_at" json:"flux_trust_bundle_acknowledged_at"`
	FluxTrustBundleError          *string    `db:"flux_trust_bundle_error" json:"flux_trust_bundle_error"`
	IsIngress                     bool       `db:"is_ingress" json:"is_ingress"`
	Settings                      *JSON      `db:"settings" json:"settings"`
	VolumeInventory               *JSON      `db:"volume_inventory" json:"volume_inventory"`
	IsBuilder                     bool       `db:"is_builder" json:"is_builder"`
	ImageCleanupFrequency         string     `db:"image_cleanup_frequency" json:"image_cleanup_frequency"`
	ImageCleanupThreshold         int64      `db:"image_cleanup_threshold" json:"image_cleanup_threshold"`
	WorkloadSetGeneration         int64      `db:"workload_set_generation" json:"workload_set_generation"`
	WorkloadSetHash               *string    `db:"workload_set_hash" json:"workload_set_hash"`
	IsGPUEnabled                  bool       `db:"is_gpu_enabled" json:"is_gpu_enabled"`
	ConcurrentBuilds              int64      `db:"concurrent_builds" json:"concurrent_builds"`
	BuildMemoryLimitBytes         *int64     `db:"build_memory_limit_bytes" json:"build_memory_limit_bytes"`
	BuildCPULimitMillis           *int64     `db:"build_cpu_limit_millis" json:"build_cpu_limit_millis"`
	BuildCacheBytes               *int64     `db:"build_cache_bytes" json:"build_cache_bytes"`
	FailoverState                 *string    `db:"failover_state" json:"failover_state"`
	FailoverStartedAt             *time.Time `db:"failover_started_at" json:"failover_started_at"`
	CreatedAt                     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                     *time.Time `db:"updated_at" json:"updated_at"`
}

func (Node) TableName() string  { return "nodes" }
func (Node) RecordKind() string { return "node" }
