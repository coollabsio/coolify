package models

// NtfyNotificationSettings is a row of ntfy_notification_settings.
type NtfyNotificationSettings struct {
	ID                                    int64   `db:"id" json:"id"`
	TeamID                                int64   `db:"team_id" json:"team_id"`
	NtfyEnabled                           bool    `db:"ntfy_enabled" json:"ntfy_enabled"`
	NtfyURL                               *Secret `db:"ntfy_url" json:"-"`
	NtfyTopic                             *Secret `db:"ntfy_topic" json:"-"`
	NtfyToken                             *Secret `db:"ntfy_token" json:"-"`
	NtfyUsername                          *Secret `db:"ntfy_username" json:"-"`
	NtfyPassword                          *Secret `db:"ntfy_password" json:"-"`
	NtfyAuthMethod                        string  `db:"ntfy_auth_method" json:"ntfy_auth_method"`
	NtfyPrioritySuccessEvents             int64   `db:"ntfy_priority_success_events" json:"ntfy_priority_success_events"`
	NtfyPriorityInfoEvents                int64   `db:"ntfy_priority_info_events" json:"ntfy_priority_info_events"`
	NtfyPriorityWarningEvents             int64   `db:"ntfy_priority_warning_events" json:"ntfy_priority_warning_events"`
	NtfyPriorityErrorEvents               int64   `db:"ntfy_priority_error_events" json:"ntfy_priority_error_events"`
	DeploymentSuccessNtfyNotifications    bool    `db:"deployment_success_ntfy_notifications" json:"deployment_success_ntfy_notifications"`
	DeploymentFailureNtfyNotifications    bool    `db:"deployment_failure_ntfy_notifications" json:"deployment_failure_ntfy_notifications"`
	StatusChangeNtfyNotifications         bool    `db:"status_change_ntfy_notifications" json:"status_change_ntfy_notifications"`
	RestartLimitReachedNtfyNotifications  bool    `db:"restart_limit_reached_ntfy_notifications" json:"restart_limit_reached_ntfy_notifications"`
	BackupSuccessNtfyNotifications        bool    `db:"backup_success_ntfy_notifications" json:"backup_success_ntfy_notifications"`
	BackupFailureNtfyNotifications        bool    `db:"backup_failure_ntfy_notifications" json:"backup_failure_ntfy_notifications"`
	ScheduledTaskSuccessNtfyNotifications bool    `db:"scheduled_task_success_ntfy_notifications" json:"scheduled_task_success_ntfy_notifications"`
	ScheduledTaskFailureNtfyNotifications bool    `db:"scheduled_task_failure_ntfy_notifications" json:"scheduled_task_failure_ntfy_notifications"`
	DockerCleanupSuccessNtfyNotifications bool    `db:"docker_cleanup_success_ntfy_notifications" json:"docker_cleanup_success_ntfy_notifications"`
	DockerCleanupFailureNtfyNotifications bool    `db:"docker_cleanup_failure_ntfy_notifications" json:"docker_cleanup_failure_ntfy_notifications"`
	ServerDiskUsageNtfyNotifications      bool    `db:"server_disk_usage_ntfy_notifications" json:"server_disk_usage_ntfy_notifications"`
	ServerReachableNtfyNotifications      bool    `db:"server_reachable_ntfy_notifications" json:"server_reachable_ntfy_notifications"`
	ServerUnreachableNtfyNotifications    bool    `db:"server_unreachable_ntfy_notifications" json:"server_unreachable_ntfy_notifications"`
	ServerPatchNtfyNotifications          bool    `db:"server_patch_ntfy_notifications" json:"server_patch_ntfy_notifications"`
	ServerAutoUpdateNtfyNotifications     bool    `db:"server_auto_update_ntfy_notifications" json:"server_auto_update_ntfy_notifications"`
	TraefikOutdatedNtfyNotifications      bool    `db:"traefik_outdated_ntfy_notifications" json:"traefik_outdated_ntfy_notifications"`
	ImageVulnerabilitiesNtfyNotifications bool    `db:"image_vulnerabilities_ntfy_notifications" json:"image_vulnerabilities_ntfy_notifications"`
}

func (NtfyNotificationSettings) TableName() string  { return "ntfy_notification_settings" }
func (NtfyNotificationSettings) RecordKind() string { return "ntfy_notification_settings" }
