package models

// SlackNotificationSettings is a row of slack_notification_settings.
type SlackNotificationSettings struct {
	ID                                     int64   `db:"id" json:"id"`
	TeamID                                 int64   `db:"team_id" json:"team_id"`
	SlackEnabled                           bool    `db:"slack_enabled" json:"slack_enabled"`
	SlackWebhookURL                        *Secret `db:"slack_webhook_url" json:"-"`
	DeploymentSuccessSlackNotifications    bool    `db:"deployment_success_slack_notifications" json:"deployment_success_slack_notifications"`
	DeploymentFailureSlackNotifications    bool    `db:"deployment_failure_slack_notifications" json:"deployment_failure_slack_notifications"`
	StatusChangeSlackNotifications         bool    `db:"status_change_slack_notifications" json:"status_change_slack_notifications"`
	BackupSuccessSlackNotifications        bool    `db:"backup_success_slack_notifications" json:"backup_success_slack_notifications"`
	BackupFailureSlackNotifications        bool    `db:"backup_failure_slack_notifications" json:"backup_failure_slack_notifications"`
	ScheduledTaskSuccessSlackNotifications bool    `db:"scheduled_task_success_slack_notifications" json:"scheduled_task_success_slack_notifications"`
	ScheduledTaskFailureSlackNotifications bool    `db:"scheduled_task_failure_slack_notifications" json:"scheduled_task_failure_slack_notifications"`
	DockerCleanupSuccessSlackNotifications bool    `db:"docker_cleanup_success_slack_notifications" json:"docker_cleanup_success_slack_notifications"`
	DockerCleanupFailureSlackNotifications bool    `db:"docker_cleanup_failure_slack_notifications" json:"docker_cleanup_failure_slack_notifications"`
	ServerDiskUsageSlackNotifications      bool    `db:"server_disk_usage_slack_notifications" json:"server_disk_usage_slack_notifications"`
	ServerReachableSlackNotifications      bool    `db:"server_reachable_slack_notifications" json:"server_reachable_slack_notifications"`
	ServerUnreachableSlackNotifications    bool    `db:"server_unreachable_slack_notifications" json:"server_unreachable_slack_notifications"`
	ServerPatchSlackNotifications          bool    `db:"server_patch_slack_notifications" json:"server_patch_slack_notifications"`
	TraefikOutdatedSlackNotifications      bool    `db:"traefik_outdated_slack_notifications" json:"traefik_outdated_slack_notifications"`
	RestartLimitReachedSlackNotifications  bool    `db:"restart_limit_reached_slack_notifications" json:"restart_limit_reached_slack_notifications"`
	FailureCount                           int64   `db:"failure_count" json:"failure_count"`
	ImageVulnerabilitiesSlackNotifications bool    `db:"image_vulnerabilities_slack_notifications" json:"image_vulnerabilities_slack_notifications"`
	ServerAutoUpdateSlackNotifications     bool    `db:"server_auto_update_slack_notifications" json:"server_auto_update_slack_notifications"`
}

func (SlackNotificationSettings) TableName() string  { return "slack_notification_settings" }
func (SlackNotificationSettings) RecordKind() string { return "slack_notification_settings" }
