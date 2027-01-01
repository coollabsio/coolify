package models

import "time"

// Server is a row of servers.
type Server struct {
	ID                            int64      `db:"id" json:"id"`
	UUID                          string     `db:"uuid" json:"uuid"`
	Name                          string     `db:"name" json:"name"`
	Description                   *string    `db:"description" json:"description"`
	IP                            string     `db:"ip" json:"ip"`
	Port                          int64      `db:"port" json:"port"`
	User                          string     `db:"user" json:"user"`
	TeamID                        int64      `db:"team_id" json:"team_id"`
	PrivateKeyID                  int64      `db:"private_key_id" json:"private_key_id"`
	Proxy                         *JSON      `db:"proxy" json:"proxy"`
	CreatedAt                     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                     *time.Time `db:"updated_at" json:"updated_at"`
	UnreachableCount              int64      `db:"unreachable_count" json:"unreachable_count"`
	HighDiskUsageNotificationSent bool       `db:"high_disk_usage_notification_sent" json:"high_disk_usage_notification_sent"`
	LogDrainNotificationSent      bool       `db:"log_drain_notification_sent" json:"log_drain_notification_sent"`
	SwarmCluster                  *int64     `db:"swarm_cluster" json:"swarm_cluster"`
	ValidationLogs                *string    `db:"validation_logs" json:"validation_logs"`
	SentinelUpdatedAt             time.Time  `db:"sentinel_updated_at" json:"sentinel_updated_at"`
	DeletedAt                     *time.Time `db:"deleted_at" json:"deleted_at"`
	IPPrevious                    *string    `db:"ip_previous" json:"ip_previous"`
	HetznerServerID               *int64     `db:"hetzner_server_id" json:"hetzner_server_id"`
	CloudProviderTokenID          *int64     `db:"cloud_provider_token_id" json:"cloud_provider_token_id"`
	HetznerServerStatus           *string    `db:"hetzner_server_status" json:"hetzner_server_status"`
	IsValidating                  bool       `db:"is_validating" json:"is_validating"`
	DetectedTraefikVersion        *string    `db:"detected_traefik_version" json:"detected_traefik_version"`
	TraefikOutdatedInfo           *JSON      `db:"traefik_outdated_info" json:"traefik_outdated_info"`
	ServerMetadata                *JSON      `db:"server_metadata" json:"server_metadata"`
	VultrInstanceID               *string    `db:"vultr_instance_id" json:"vultr_instance_id"`
	VultrInstanceStatus           *string    `db:"vultr_instance_status" json:"vultr_instance_status"`
	DigitalOceanDropletID         *int64     `db:"digitalocean_droplet_id" json:"digitalocean_droplet_id"`
	DigitalOceanDropletStatus     *string    `db:"digitalocean_droplet_status" json:"digitalocean_droplet_status"`
	HostingerVirtualMachineID     *int64     `db:"hostinger_virtual_machine_id" json:"hostinger_virtual_machine_id"`
	HostingerVirtualMachineStatus *string    `db:"hostinger_virtual_machine_status" json:"hostinger_virtual_machine_status"`
	SentinelWaitingSince          *time.Time `db:"sentinel_waiting_since" json:"sentinel_waiting_since"`
	ProxyErrorPage                *string    `db:"proxy_error_page" json:"-"`
	CanvasPosition                *JSON      `db:"canvas_position" json:"canvas_position"`
}

func (Server) TableName() string  { return "servers" }
func (Server) RecordKind() string { return "server" }
func (Server) softDeletes()       {}
