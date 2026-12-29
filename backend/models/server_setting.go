package models

import "time"

// ServerSetting is a row of server_settings.
type ServerSetting struct {
	ID                                       int64      `db:"id" json:"id"`
	IsSwarmManager                           bool       `db:"is_swarm_manager" json:"is_swarm_manager"`
	IsJumpServer                             bool       `db:"is_jump_server" json:"is_jump_server"`
	IsBuildServer                            bool       `db:"is_build_server" json:"-"`
	IsReachable                              bool       `db:"is_reachable" json:"is_reachable"`
	IsUsable                                 bool       `db:"is_usable" json:"is_usable"`
	ServerID                                 int64      `db:"server_id" json:"server_id"`
	CreatedAt                                *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                                *time.Time `db:"updated_at" json:"updated_at"`
	WildcardDomain                           *string    `db:"wildcard_domain" json:"wildcard_domain"`
	IsCloudflareTunnel                       bool       `db:"is_cloudflare_tunnel" json:"is_cloudflare_tunnel"`
	IsSwarmWorker                            bool       `db:"is_swarm_worker" json:"is_swarm_worker"`
	ConcurrentBuilds                         int64      `db:"concurrent_builds" json:"concurrent_builds"`
	DynamicTimeout                           int64      `db:"dynamic_timeout" json:"dynamic_timeout"`
	ForceDisabled                            bool       `db:"force_disabled" json:"force_disabled"`
	IsMetricsEnabled                         bool       `db:"is_metrics_enabled" json:"is_metrics_enabled"`
	GenerateExactLabels                      bool       `db:"generate_exact_labels" json:"generate_exact_labels"`
	ForceDockerCleanup                       bool       `db:"force_docker_cleanup" json:"force_docker_cleanup"`
	DockerCleanupFrequency                   string     `db:"docker_cleanup_frequency" json:"docker_cleanup_frequency"`
	DockerCleanupThreshold                   int64      `db:"docker_cleanup_threshold" json:"docker_cleanup_threshold"`
	ServerTimezone                           string     `db:"server_timezone" json:"server_timezone"`
	DeleteUnusedVolumes                      bool       `db:"delete_unused_volumes" json:"delete_unused_volumes"`
	DeleteUnusedNetworks                     bool       `db:"delete_unused_networks" json:"delete_unused_networks"`
	IsSentinelEnabled                        bool       `db:"is_sentinel_enabled" json:"is_sentinel_enabled"`
	SentinelToken                            *Secret    `db:"sentinel_token" json:"-"`
	SentinelMetricsRefreshRateSeconds        int64      `db:"sentinel_metrics_refresh_rate_seconds" json:"sentinel_metrics_refresh_rate_seconds"`
	SentinelMetricsHistoryDays               int64      `db:"sentinel_metrics_history_days" json:"sentinel_metrics_history_days"`
	SentinelPushIntervalSeconds              int64      `db:"sentinel_push_interval_seconds" json:"sentinel_push_interval_seconds"`
	SentinelCustomURL                        *string    `db:"sentinel_custom_url" json:"-"`
	ServerDiskUsageNotificationThreshold     int64      `db:"server_disk_usage_notification_threshold" json:"server_disk_usage_notification_threshold"`
	IsSentinelDebugEnabled                   bool       `db:"is_sentinel_debug_enabled" json:"is_sentinel_debug_enabled"`
	ServerDiskUsageCheckFrequency            string     `db:"server_disk_usage_check_frequency" json:"server_disk_usage_check_frequency"`
	IsTerminalEnabled                        bool       `db:"is_terminal_enabled" json:"is_terminal_enabled"`
	DeploymentQueueLimit                     int64      `db:"deployment_queue_limit" json:"deployment_queue_limit"`
	DisableApplicationImageRetention         bool       `db:"disable_application_image_retention" json:"disable_application_image_retention"`
	ConnectionTimeout                        int64      `db:"connection_timeout" json:"connection_timeout"`
	IsTrafficAnalyticsEnabled                bool       `db:"is_traffic_analytics_enabled" json:"is_traffic_analytics_enabled"`
	GeoipMaxmindLicenseKey                   *Secret    `db:"geoip_maxmind_license_key" json:"-"`
	TrafficTopn                              int64      `db:"traffic_topn" json:"traffic_topn"`
	TrafficSampleThreshold                   int64      `db:"traffic_sample_threshold" json:"traffic_sample_threshold"`
	TrafficRetention1hDays                   int64      `db:"traffic_retention_1h_days" json:"traffic_retention_1h_days"`
	TrafficRetention1dDays                   int64      `db:"traffic_retention_1d_days" json:"traffic_retention_1d_days"`
	IsGeoipEnabled                           bool       `db:"is_geoip_enabled" json:"is_geoip_enabled"`
	GeoipRefreshDays                         int64      `db:"geoip_refresh_days" json:"geoip_refresh_days"`
	DockerVersion                            *string    `db:"docker_version" json:"docker_version"`
	DockerVersionCheckedAt                   *time.Time `db:"docker_version_checked_at" json:"docker_version_checked_at"`
	ComposeVersion                           *string    `db:"compose_version" json:"compose_version"`
	ComposeVersionCheckedAt                  *time.Time `db:"compose_version_checked_at" json:"compose_version_checked_at"`
	BackupCompressionCPUPercentage           int64      `db:"backup_compression_cpu_percentage" json:"backup_compression_cpu_percentage"`
	ServerRole                               *string    `db:"server_role" json:"server_role"`
	ServerDiskUsageNotificationIntervalHours int64      `db:"server_disk_usage_notification_interval_hours" json:"server_disk_usage_notification_interval_hours"`
	TrafficIPMode                            string     `db:"traffic_ip_mode" json:"traffic_ip_mode"`
	CloudflareTunnelID                       *string    `db:"cloudflare_tunnel_id" json:"cloudflare_tunnel_id"`
	CloudflareTunnelAccountID                *string    `db:"cloudflare_tunnel_account_id" json:"cloudflare_tunnel_account_id"`
	CloudflareTunnelIntegrationTokenID       *int64     `db:"cloudflare_tunnel_integration_token_id" json:"cloudflare_tunnel_integration_token_id"`
	TraefikCertificateResolver               *string    `db:"traefik_certificate_resolver" json:"traefik_certificate_resolver"`
	PatchCheckFrequency                      *string    `db:"patch_check_frequency" json:"patch_check_frequency"`
	PatchCheckResult                         *JSON      `db:"patch_check_result" json:"-"`
	PatchCheckError                          *string    `db:"patch_check_error" json:"-"`
	PatchCheckedAt                           *time.Time `db:"patch_checked_at" json:"patch_checked_at"`
	IsAutoSecurityUpdatesEnabled             bool       `db:"is_auto_security_updates_enabled" json:"is_auto_security_updates_enabled"`
	AutoSecurityUpdatesTime                  string     `db:"auto_security_updates_time" json:"auto_security_updates_time"`
	IsImageScanEnabled                       bool       `db:"is_image_scan_enabled" json:"is_image_scan_enabled"`
	ImageCandidateScansToday                 int64      `db:"image_candidate_scans_today" json:"image_candidate_scans_today"`
	ImageCandidateScansDate                  *time.Time `db:"image_candidate_scans_date" json:"image_candidate_scans_date"`
	AutoSecurityUpdatesLastRun               *JSON      `db:"auto_security_updates_last_run" json:"auto_security_updates_last_run"`
	SSHHostKey                               *string    `db:"ssh_host_key" json:"ssh_host_key"`
	SSHHostKeySource                         *string    `db:"ssh_host_key_source" json:"ssh_host_key_source"`
	SSHHostKeyTrustedAt                      *time.Time `db:"ssh_host_key_trusted_at" json:"ssh_host_key_trusted_at"`
	SSHHostKeyPending                        *string    `db:"ssh_host_key_pending" json:"ssh_host_key_pending"`
	IsSSHHostKeyCheckDisabled                bool       `db:"is_ssh_host_key_check_disabled" json:"is_ssh_host_key_check_disabled"`
	IsSSHHostKeyCheckEnforced                bool       `db:"is_ssh_host_key_check_enforced" json:"is_ssh_host_key_check_enforced"`
	ImageScanMemoryMb                        int64      `db:"image_scan_memory_mb" json:"image_scan_memory_mb"`
	ImageScanSyftTimeout                     int64      `db:"image_scan_syft_timeout" json:"image_scan_syft_timeout"`
	ImageScanGrypeTimeout                    int64      `db:"image_scan_grype_timeout" json:"image_scan_grype_timeout"`
	ImageScanCPUs                            string     `db:"image_scan_cpus" json:"image_scan_cpus"`
	LogdrainType                             *string    `db:"logdrain_type" json:"logdrain_type"`
	LogdrainConfig                           *Secret    `db:"logdrain_config" json:"-"`
	IsContainerLogArchiveEnabled             bool       `db:"is_container_log_archive_enabled" json:"is_container_log_archive_enabled"`
	PublicIPv4                               *string    `db:"public_ipv4" json:"public_ipv4"`
	PublicIPv6                               *string    `db:"public_ipv6" json:"public_ipv6"`
	IsSentinelPullEnabled                    bool       `db:"is_sentinel_pull_enabled" json:"is_sentinel_pull_enabled"`
	LogArchiveMaxFileMb                      int64      `db:"log_archive_max_file_mb" json:"log_archive_max_file_mb"`
	LogArchiveMaxTotalMb                     int64      `db:"log_archive_max_total_mb" json:"log_archive_max_total_mb"`
	LogArchiveRetentionDays                  int64      `db:"log_archive_retention_days" json:"log_archive_retention_days"`
	ImageRescanDays                          int64      `db:"image_rescan_days" json:"image_rescan_days"`
	IsBuildServerSentinelEnabled             bool       `db:"is_build_server_sentinel_enabled" json:"is_build_server_sentinel_enabled"`
}

func (ServerSetting) TableName() string  { return "server_settings" }
func (ServerSetting) RecordKind() string { return "server_setting" }
