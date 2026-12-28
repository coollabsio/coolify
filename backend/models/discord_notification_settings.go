package models

// DiscordNotificationSettings is a row of discord_notification_settings.
type DiscordNotificationSettings struct {
	ID                                       int64   `db:"id" json:"id"`
	TeamID                                   int64   `db:"team_id" json:"team_id"`
	DiscordEnabled                           bool    `db:"discord_enabled" json:"discord_enabled"`
	DiscordWebhookURL                        *Secret `db:"discord_webhook_url" json:"-"`
	DeploymentSuccessDiscordNotifications    bool    `db:"deployment_success_discord_notifications" json:"deployment_success_discord_notifications"`
	DeploymentFailureDiscordNotifications    bool    `db:"deployment_failure_discord_notifications" json:"deployment_failure_discord_notifications"`
	StatusChangeDiscordNotifications         bool    `db:"status_change_discord_notifications" json:"status_change_discord_notifications"`
	BackupSuccessDiscordNotifications        bool    `db:"backup_success_discord_notifications" json:"backup_success_discord_notifications"`
	BackupFailureDiscordNotifications        bool    `db:"backup_failure_discord_notifications" json:"backup_failure_discord_notifications"`
	ScheduledTaskSuccessDiscordNotifications bool    `db:"scheduled_task_success_discord_notifications" json:"scheduled_task_success_discord_notifications"`
	ScheduledTaskFailureDiscordNotifications bool    `db:"scheduled_task_failure_discord_notifications" json:"scheduled_task_failure_discord_notifications"`
	DockerCleanupSuccessDiscordNotifications bool    `db:"docker_cleanup_success_discord_notifications" json:"docker_cleanup_success_discord_notifications"`
	DockerCleanupFailureDiscordNotifications bool    `db:"docker_cleanup_failure_discord_notifications" json:"docker_cleanup_failure_discord_notifications"`
	ServerDiskUsageDiscordNotifications      bool    `db:"server_disk_usage_discord_notifications" json:"server_disk_usage_discord_notifications"`
	ServerReachableDiscordNotifications      bool    `db:"server_reachable_discord_notifications" json:"server_reachable_discord_notifications"`
	ServerUnreachableDiscordNotifications    bool    `db:"server_unreachable_discord_notifications" json:"server_unreachable_discord_notifications"`
	DiscordPingEnabled                       bool    `db:"discord_ping_enabled" json:"discord_ping_enabled"`
	ServerPatchDiscordNotifications          bool    `db:"server_patch_discord_notifications" json:"server_patch_discord_notifications"`
	TraefikOutdatedDiscordNotifications      bool    `db:"traefik_outdated_discord_notifications" json:"traefik_outdated_discord_notifications"`
	RestartLimitReachedDiscordNotifications  bool    `db:"restart_limit_reached_discord_notifications" json:"restart_limit_reached_discord_notifications"`
	FailureCount                             int64   `db:"failure_count" json:"failure_count"`
	ImageVulnerabilitiesDiscordNotifications bool    `db:"image_vulnerabilities_discord_notifications" json:"image_vulnerabilities_discord_notifications"`
	ServerAutoUpdateDiscordNotifications     bool    `db:"server_auto_update_discord_notifications" json:"server_auto_update_discord_notifications"`
	DiscordPingText                          *string `db:"discord_ping_text" json:"discord_ping_text"`
}

func (DiscordNotificationSettings) TableName() string  { return "discord_notification_settings" }
func (DiscordNotificationSettings) RecordKind() string { return "discord_notification_settings" }
