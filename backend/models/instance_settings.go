package models

import "time"

// InstanceSettings is a row of instance_settings.
type InstanceSettings struct {
	ID                                  int64      `db:"id" json:"id"`
	PublicIPv4                          *string    `db:"public_ipv4" json:"public_ipv4"`
	PublicIPv6                          *string    `db:"public_ipv6" json:"public_ipv6"`
	FQDN                                *string    `db:"fqdn" json:"fqdn"`
	PublicPortMin                       int64      `db:"public_port_min" json:"public_port_min"`
	PublicPortMax                       int64      `db:"public_port_max" json:"public_port_max"`
	DoNotTrack                          bool       `db:"do_not_track" json:"do_not_track"`
	IsAutoUpdateEnabled                 bool       `db:"is_auto_update_enabled" json:"is_auto_update_enabled"`
	IsRegistrationEnabled               bool       `db:"is_registration_enabled" json:"is_registration_enabled"`
	CreatedAt                           *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                           *time.Time `db:"updated_at" json:"updated_at"`
	NextChannel                         bool       `db:"next_channel" json:"next_channel"`
	SMTPEnabled                         bool       `db:"smtp_enabled" json:"smtp_enabled"`
	SMTPFromAddress                     *Secret    `db:"smtp_from_address" json:"-"`
	SMTPFromName                        *Secret    `db:"smtp_from_name" json:"-"`
	SMTPRecipients                      *Secret    `db:"smtp_recipients" json:"-"`
	SMTPHost                            *Secret    `db:"smtp_host" json:"-"`
	SMTPPort                            *int64     `db:"smtp_port" json:"smtp_port"`
	SMTPEncryption                      *string    `db:"smtp_encryption" json:"smtp_encryption"`
	SMTPUsername                        *Secret    `db:"smtp_username" json:"-"`
	SMTPPassword                        *Secret    `db:"smtp_password" json:"-"`
	SMTPTimeout                         *int64     `db:"smtp_timeout" json:"smtp_timeout"`
	ResendEnabled                       bool       `db:"resend_enabled" json:"resend_enabled"`
	ResendAPIKey                        *Secret    `db:"resend_api_key" json:"-"`
	IsDNSValidationEnabled              bool       `db:"is_dns_validation_enabled" json:"is_dns_validation_enabled"`
	CustomDNSServers                    *string    `db:"custom_dns_servers" json:"custom_dns_servers"`
	InstanceName                        *string    `db:"instance_name" json:"instance_name"`
	IsAPIEnabled                        bool       `db:"is_api_enabled" json:"is_api_enabled"`
	AllowedIPs                          *string    `db:"allowed_ips" json:"allowed_ips"`
	AutoUpdateFrequency                 string     `db:"auto_update_frequency" json:"auto_update_frequency"`
	UpdateCheckFrequency                string     `db:"update_check_frequency" json:"update_check_frequency"`
	NewVersionAvailable                 bool       `db:"new_version_available" json:"new_version_available"`
	InstanceTimezone                    string     `db:"instance_timezone" json:"instance_timezone"`
	HelperVersion                       string     `db:"helper_version" json:"helper_version"`
	DisableTwoStepConfirmation          bool       `db:"disable_two_step_confirmation" json:"disable_two_step_confirmation"`
	IsSponsorshipPopupEnabled           bool       `db:"is_sponsorship_popup_enabled" json:"is_sponsorship_popup_enabled"`
	DevHelperVersion                    *string    `db:"dev_helper_version" json:"dev_helper_version"`
	IsWireNavigateEnabled               bool       `db:"is_wire_navigate_enabled" json:"is_wire_navigate_enabled"`
	DockerRegistryURL                   string     `db:"docker_registry_url" json:"docker_registry_url"`
	IsMCPServerEnabled                  bool       `db:"is_mcp_server_enabled" json:"is_mcp_server_enabled"`
	DisableRegistrationWhenOAuthEnabled bool       `db:"disable_registration_when_oauth_enabled" json:"disable_registration_when_oauth_enabled"`
	WebhookAllowedInternalHosts         *JSON      `db:"webhook_allowed_internal_hosts" json:"webhook_allowed_internal_hosts"`
	WebhookAllowLocalhost               bool       `db:"webhook_allow_localhost" json:"webhook_allow_localhost"`
	DomainConnectPrivateKey             *Secret    `db:"domain_connect_private_key" json:"-"`
	AvatarStorageType                   string     `db:"avatar_storage_type" json:"avatar_storage_type"`
	AvatarS3StorageID                   *int64     `db:"avatar_s3_storage_id" json:"avatar_s3_storage_id"`
	IsDashboardForceHTTPSEnabled        bool       `db:"is_dashboard_force_https_enabled" json:"is_dashboard_force_https_enabled"`
	SMTPEhloDomain                      *string    `db:"smtp_ehlo_domain" json:"smtp_ehlo_domain"`
	ImageCDNURL                         *string    `db:"image_cdn_url" json:"image_cdn_url"`
	IsBackupBeforeUpdateEnabled         bool       `db:"is_backup_before_update_enabled" json:"is_backup_before_update_enabled"`
	IsPasskeyEnabled                    bool       `db:"is_passkey_enabled" json:"is_passkey_enabled"`
	FileDownloadS3StorageID             *int64     `db:"file_download_s3_storage_id" json:"file_download_s3_storage_id"`
	ServerValidationRateLimitSeconds    int64      `db:"server_validation_rate_limit_seconds" json:"server_validation_rate_limit_seconds"`
	ServerValidationMaxFailuresPerIP    int64      `db:"server_validation_max_failures_per_ip" json:"server_validation_max_failures_per_ip"`
	ServerValidationMaxFailuresPerTeam  int64      `db:"server_validation_max_failures_per_team" json:"server_validation_max_failures_per_team"`
	UpdateChannel                       string     `db:"update_channel" json:"update_channel"`
	UpdateCustomTag                     *string    `db:"update_custom_tag" json:"update_custom_tag"`
	PreviousUpdateChannel               *string    `db:"previous_update_channel" json:"previous_update_channel"`
	NotificationFromAddress             *Secret    `db:"notification_from_address" json:"-"`
	NotificationFromName                *Secret    `db:"notification_from_name" json:"-"`
	SMTPServerName                      *string    `db:"smtp_server_name" json:"smtp_server_name"`
	SMTPServers                         *Secret    `db:"smtp_servers" json:"-"`
	AutoUpdateTargetVersion             *string    `db:"auto_update_target_version" json:"auto_update_target_version"`
	AutoUpdateStartedAt                 *time.Time `db:"auto_update_started_at" json:"auto_update_started_at"`
	ResendFromAddress                   *Secret    `db:"resend_from_address" json:"-"`
	ResendFromName                      *Secret    `db:"resend_from_name" json:"-"`
	CustomTheme                         *string    `db:"custom_theme" json:"custom_theme"`
	IsTerminalAPIEnabled                bool       `db:"is_terminal_api_enabled" json:"is_terminal_api_enabled"`
	UploadS3StorageID                   *int64     `db:"upload_s3_storage_id" json:"upload_s3_storage_id"`
	TrustedProxies                      *string    `db:"trusted_proxies" json:"trusted_proxies"`
	InstanceUUID                        *string    `db:"instance_uuid" json:"instance_uuid"`
	IsNodesEnabled                      bool       `db:"is_nodes_enabled" json:"is_nodes_enabled"`
	FluxHost                            *string    `db:"flux_host" json:"flux_host"`
	FluxPort                            *int64     `db:"flux_port" json:"flux_port"`
	FluxSigningKeyID                    *string    `db:"flux_signing_key_id" json:"flux_signing_key_id"`
	FluxSigningPublicKey                *string    `db:"flux_signing_public_key" json:"flux_signing_public_key"`
	FluxSigningPrivateKey               *Secret    `db:"flux_signing_private_key" json:"-"`
	FluxInternalToken                   *Secret    `db:"flux_internal_token" json:"-"`
}

func (InstanceSettings) TableName() string  { return "instance_settings" }
func (InstanceSettings) RecordKind() string { return "instance_settings" }
