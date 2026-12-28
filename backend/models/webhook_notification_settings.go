package models

// WebhookNotificationSettings is a row of webhook_notification_settings.
type WebhookNotificationSettings struct {
	ID                                       int64   `db:"id" json:"id"`
	TeamID                                   int64   `db:"team_id" json:"team_id"`
	WebhookEnabled                           bool    `db:"webhook_enabled" json:"webhook_enabled"`
	WebhookURL                               *Secret `db:"webhook_url" json:"-"`
	DeploymentSuccessWebhookNotifications    bool    `db:"deployment_success_webhook_notifications" json:"deployment_success_webhook_notifications"`
	DeploymentFailureWebhookNotifications    bool    `db:"deployment_failure_webhook_notifications" json:"deployment_failure_webhook_notifications"`
	StatusChangeWebhookNotifications         bool    `db:"status_change_webhook_notifications" json:"status_change_webhook_notifications"`
	BackupSuccessWebhookNotifications        bool    `db:"backup_success_webhook_notifications" json:"backup_success_webhook_notifications"`
	BackupFailureWebhookNotifications        bool    `db:"backup_failure_webhook_notifications" json:"backup_failure_webhook_notifications"`
	ScheduledTaskSuccessWebhookNotifications bool    `db:"scheduled_task_success_webhook_notifications" json:"scheduled_task_success_webhook_notifications"`
	ScheduledTaskFailureWebhookNotifications bool    `db:"scheduled_task_failure_webhook_notifications" json:"scheduled_task_failure_webhook_notifications"`
	DockerCleanupSuccessWebhookNotifications bool    `db:"docker_cleanup_success_webhook_notifications" json:"docker_cleanup_success_webhook_notifications"`
	DockerCleanupFailureWebhookNotifications bool    `db:"docker_cleanup_failure_webhook_notifications" json:"docker_cleanup_failure_webhook_notifications"`
	ServerDiskUsageWebhookNotifications      bool    `db:"server_disk_usage_webhook_notifications" json:"server_disk_usage_webhook_notifications"`
	ServerReachableWebhookNotifications      bool    `db:"server_reachable_webhook_notifications" json:"server_reachable_webhook_notifications"`
	ServerUnreachableWebhookNotifications    bool    `db:"server_unreachable_webhook_notifications" json:"server_unreachable_webhook_notifications"`
	ServerPatchWebhookNotifications          bool    `db:"server_patch_webhook_notifications" json:"server_patch_webhook_notifications"`
	TraefikOutdatedWebhookNotifications      bool    `db:"traefik_outdated_webhook_notifications" json:"traefik_outdated_webhook_notifications"`
	RestartLimitReachedWebhookNotifications  bool    `db:"restart_limit_reached_webhook_notifications" json:"restart_limit_reached_webhook_notifications"`
	FailureCount                             int64   `db:"failure_count" json:"failure_count"`
	ImageVulnerabilitiesWebhookNotifications bool    `db:"image_vulnerabilities_webhook_notifications" json:"image_vulnerabilities_webhook_notifications"`
	ServerAutoUpdateWebhookNotifications     bool    `db:"server_auto_update_webhook_notifications" json:"server_auto_update_webhook_notifications"`
	WebhookAuthorizationHeader               *Secret `db:"webhook_authorization_header" json:"-"`
}

func (WebhookNotificationSettings) TableName() string  { return "webhook_notification_settings" }
func (WebhookNotificationSettings) RecordKind() string { return "webhook_notification_settings" }
