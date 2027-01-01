package models

// GotifyNotificationSettings is a row of gotify_notification_settings.
type GotifyNotificationSettings struct {
	ID                                      int64   `db:"id" json:"id"`
	TeamID                                  int64   `db:"team_id" json:"team_id"`
	GotifyEnabled                           bool    `db:"gotify_enabled" json:"gotify_enabled"`
	GotifyURL                               *Secret `db:"gotify_url" json:"-"`
	GotifyToken                             *Secret `db:"gotify_token" json:"-"`
	DeploymentSuccessGotifyNotifications    bool    `db:"deployment_success_gotify_notifications" json:"deployment_success_gotify_notifications"`
	DeploymentFailureGotifyNotifications    bool    `db:"deployment_failure_gotify_notifications" json:"deployment_failure_gotify_notifications"`
	StatusChangeGotifyNotifications         bool    `db:"status_change_gotify_notifications" json:"status_change_gotify_notifications"`
	RestartLimitReachedGotifyNotifications  bool    `db:"restart_limit_reached_gotify_notifications" json:"restart_limit_reached_gotify_notifications"`
	BackupSuccessGotifyNotifications        bool    `db:"backup_success_gotify_notifications" json:"backup_success_gotify_notifications"`
	BackupFailureGotifyNotifications        bool    `db:"backup_failure_gotify_notifications" json:"backup_failure_gotify_notifications"`
	ScheduledTaskSuccessGotifyNotifications bool    `db:"scheduled_task_success_gotify_notifications" json:"scheduled_task_success_gotify_notifications"`
	ScheduledTaskFailureGotifyNotifications bool    `db:"scheduled_task_failure_gotify_notifications" json:"scheduled_task_failure_gotify_notifications"`
	DockerCleanupSuccessGotifyNotifications bool    `db:"docker_cleanup_success_gotify_notifications" json:"docker_cleanup_success_gotify_notifications"`
	DockerCleanupFailureGotifyNotifications bool    `db:"docker_cleanup_failure_gotify_notifications" json:"docker_cleanup_failure_gotify_notifications"`
	ServerDiskUsageGotifyNotifications      bool    `db:"server_disk_usage_gotify_notifications" json:"server_disk_usage_gotify_notifications"`
	ServerReachableGotifyNotifications      bool    `db:"server_reachable_gotify_notifications" json:"server_reachable_gotify_notifications"`
	ServerUnreachableGotifyNotifications    bool    `db:"server_unreachable_gotify_notifications" json:"server_unreachable_gotify_notifications"`
	ServerPatchGotifyNotifications          bool    `db:"server_patch_gotify_notifications" json:"server_patch_gotify_notifications"`
	ServerAutoUpdateGotifyNotifications     bool    `db:"server_auto_update_gotify_notifications" json:"server_auto_update_gotify_notifications"`
	TraefikOutdatedGotifyNotifications      bool    `db:"traefik_outdated_gotify_notifications" json:"traefik_outdated_gotify_notifications"`
	ImageVulnerabilitiesGotifyNotifications bool    `db:"image_vulnerabilities_gotify_notifications" json:"image_vulnerabilities_gotify_notifications"`
	FailureCount                            int64   `db:"failure_count" json:"failure_count"`
}

func (GotifyNotificationSettings) TableName() string  { return "gotify_notification_settings" }
func (GotifyNotificationSettings) RecordKind() string { return "gotify_notification_settings" }
