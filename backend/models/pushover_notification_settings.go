package models

// PushoverNotificationSettings is a row of pushover_notification_settings.
type PushoverNotificationSettings struct {
	ID                                        int64   `db:"id" json:"id"`
	TeamID                                    int64   `db:"team_id" json:"team_id"`
	PushoverEnabled                           bool    `db:"pushover_enabled" json:"pushover_enabled"`
	PushoverUserKey                           *Secret `db:"pushover_user_key" json:"-"`
	PushoverAPIToken                          *Secret `db:"pushover_api_token" json:"-"`
	DeploymentSuccessPushoverNotifications    bool    `db:"deployment_success_pushover_notifications" json:"deployment_success_pushover_notifications"`
	DeploymentFailurePushoverNotifications    bool    `db:"deployment_failure_pushover_notifications" json:"deployment_failure_pushover_notifications"`
	StatusChangePushoverNotifications         bool    `db:"status_change_pushover_notifications" json:"status_change_pushover_notifications"`
	BackupSuccessPushoverNotifications        bool    `db:"backup_success_pushover_notifications" json:"backup_success_pushover_notifications"`
	BackupFailurePushoverNotifications        bool    `db:"backup_failure_pushover_notifications" json:"backup_failure_pushover_notifications"`
	ScheduledTaskSuccessPushoverNotifications bool    `db:"scheduled_task_success_pushover_notifications" json:"scheduled_task_success_pushover_notifications"`
	ScheduledTaskFailurePushoverNotifications bool    `db:"scheduled_task_failure_pushover_notifications" json:"scheduled_task_failure_pushover_notifications"`
	DockerCleanupSuccessPushoverNotifications bool    `db:"docker_cleanup_success_pushover_notifications" json:"docker_cleanup_success_pushover_notifications"`
	DockerCleanupFailurePushoverNotifications bool    `db:"docker_cleanup_failure_pushover_notifications" json:"docker_cleanup_failure_pushover_notifications"`
	ServerDiskUsagePushoverNotifications      bool    `db:"server_disk_usage_pushover_notifications" json:"server_disk_usage_pushover_notifications"`
	ServerReachablePushoverNotifications      bool    `db:"server_reachable_pushover_notifications" json:"server_reachable_pushover_notifications"`
	ServerUnreachablePushoverNotifications    bool    `db:"server_unreachable_pushover_notifications" json:"server_unreachable_pushover_notifications"`
	ServerPatchPushoverNotifications          bool    `db:"server_patch_pushover_notifications" json:"server_patch_pushover_notifications"`
	TraefikOutdatedPushoverNotifications      bool    `db:"traefik_outdated_pushover_notifications" json:"traefik_outdated_pushover_notifications"`
	RestartLimitReachedPushoverNotifications  bool    `db:"restart_limit_reached_pushover_notifications" json:"restart_limit_reached_pushover_notifications"`
	FailureCount                              int64   `db:"failure_count" json:"failure_count"`
	ImageVulnerabilitiesPushoverNotifications bool    `db:"image_vulnerabilities_pushover_notifications" json:"image_vulnerabilities_pushover_notifications"`
	ServerAutoUpdatePushoverNotifications     bool    `db:"server_auto_update_pushover_notifications" json:"server_auto_update_pushover_notifications"`
}

func (PushoverNotificationSettings) TableName() string  { return "pushover_notification_settings" }
func (PushoverNotificationSettings) RecordKind() string { return "pushover_notification_settings" }
