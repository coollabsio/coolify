package models

// TelegramNotificationSettings is a row of telegram_notification_settings.
type TelegramNotificationSettings struct {
	ID                                                int64   `db:"id" json:"id"`
	TeamID                                            int64   `db:"team_id" json:"team_id"`
	TelegramEnabled                                   bool    `db:"telegram_enabled" json:"telegram_enabled"`
	TelegramToken                                     *Secret `db:"telegram_token" json:"-"`
	TelegramChatID                                    *Secret `db:"telegram_chat_id" json:"-"`
	DeploymentSuccessTelegramNotifications            bool    `db:"deployment_success_telegram_notifications" json:"deployment_success_telegram_notifications"`
	DeploymentFailureTelegramNotifications            bool    `db:"deployment_failure_telegram_notifications" json:"deployment_failure_telegram_notifications"`
	StatusChangeTelegramNotifications                 bool    `db:"status_change_telegram_notifications" json:"status_change_telegram_notifications"`
	BackupSuccessTelegramNotifications                bool    `db:"backup_success_telegram_notifications" json:"backup_success_telegram_notifications"`
	BackupFailureTelegramNotifications                bool    `db:"backup_failure_telegram_notifications" json:"backup_failure_telegram_notifications"`
	ScheduledTaskSuccessTelegramNotifications         bool    `db:"scheduled_task_success_telegram_notifications" json:"scheduled_task_success_telegram_notifications"`
	ScheduledTaskFailureTelegramNotifications         bool    `db:"scheduled_task_failure_telegram_notifications" json:"scheduled_task_failure_telegram_notifications"`
	DockerCleanupSuccessTelegramNotifications         bool    `db:"docker_cleanup_success_telegram_notifications" json:"docker_cleanup_success_telegram_notifications"`
	DockerCleanupFailureTelegramNotifications         bool    `db:"docker_cleanup_failure_telegram_notifications" json:"docker_cleanup_failure_telegram_notifications"`
	ServerDiskUsageTelegramNotifications              bool    `db:"server_disk_usage_telegram_notifications" json:"server_disk_usage_telegram_notifications"`
	ServerReachableTelegramNotifications              bool    `db:"server_reachable_telegram_notifications" json:"server_reachable_telegram_notifications"`
	ServerUnreachableTelegramNotifications            bool    `db:"server_unreachable_telegram_notifications" json:"server_unreachable_telegram_notifications"`
	TelegramNotificationsDeploymentSuccessThreadID    *Secret `db:"telegram_notifications_deployment_success_thread_id" json:"-"`
	TelegramNotificationsDeploymentFailureThreadID    *Secret `db:"telegram_notifications_deployment_failure_thread_id" json:"-"`
	TelegramNotificationsStatusChangeThreadID         *Secret `db:"telegram_notifications_status_change_thread_id" json:"-"`
	TelegramNotificationsBackupSuccessThreadID        *Secret `db:"telegram_notifications_backup_success_thread_id" json:"-"`
	TelegramNotificationsBackupFailureThreadID        *Secret `db:"telegram_notifications_backup_failure_thread_id" json:"-"`
	TelegramNotificationsScheduledTaskSuccessThreadID *Secret `db:"telegram_notifications_scheduled_task_success_thread_id" json:"-"`
	TelegramNotificationsScheduledTaskFailureThreadID *Secret `db:"telegram_notifications_scheduled_task_failure_thread_id" json:"-"`
	TelegramNotificationsDockerCleanupSuccessThreadID *Secret `db:"telegram_notifications_docker_cleanup_success_thread_id" json:"-"`
	TelegramNotificationsDockerCleanupFailureThreadID *Secret `db:"telegram_notifications_docker_cleanup_failure_thread_id" json:"-"`
	TelegramNotificationsServerDiskUsageThreadID      *Secret `db:"telegram_notifications_server_disk_usage_thread_id" json:"-"`
	TelegramNotificationsServerReachableThreadID      *Secret `db:"telegram_notifications_server_reachable_thread_id" json:"-"`
	TelegramNotificationsServerUnreachableThreadID    *Secret `db:"telegram_notifications_server_unreachable_thread_id" json:"-"`
	ServerPatchTelegramNotifications                  bool    `db:"server_patch_telegram_notifications" json:"server_patch_telegram_notifications"`
	TelegramNotificationsServerPatchThreadID          *Secret `db:"telegram_notifications_server_patch_thread_id" json:"-"`
	TelegramNotificationsTraefikOutdatedThreadID      *Secret `db:"telegram_notifications_traefik_outdated_thread_id" json:"-"`
	TraefikOutdatedTelegramNotifications              bool    `db:"traefik_outdated_telegram_notifications" json:"traefik_outdated_telegram_notifications"`
	RestartLimitReachedTelegramNotifications          bool    `db:"restart_limit_reached_telegram_notifications" json:"restart_limit_reached_telegram_notifications"`
	TelegramNotificationsRestartLimitReachedThreadID  *Secret `db:"telegram_notifications_restart_limit_reached_thread_id" json:"-"`
	FailureCount                                      int64   `db:"failure_count" json:"failure_count"`
	ImageVulnerabilitiesTelegramNotifications         bool    `db:"image_vulnerabilities_telegram_notifications" json:"image_vulnerabilities_telegram_notifications"`
	TelegramNotificationsImageVulnerabilitiesThreadID *Secret `db:"telegram_notifications_image_vulnerabilities_thread_id" json:"-"`
	ServerAutoUpdateTelegramNotifications             bool    `db:"server_auto_update_telegram_notifications" json:"server_auto_update_telegram_notifications"`
	TelegramNotificationsServerAutoUpdateThreadID     *Secret `db:"telegram_notifications_server_auto_update_thread_id" json:"-"`
}

func (TelegramNotificationSettings) TableName() string  { return "telegram_notification_settings" }
func (TelegramNotificationSettings) RecordKind() string { return "telegram_notification_settings" }
