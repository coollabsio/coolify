package models

// EmailNotificationSettings is a row of email_notification_settings.
type EmailNotificationSettings struct {
	ID                                        int64   `db:"id" json:"id"`
	TeamID                                    int64   `db:"team_id" json:"team_id"`
	SMTPEnabled                               bool    `db:"smtp_enabled" json:"smtp_enabled"`
	SMTPFromAddress                           *Secret `db:"smtp_from_address" json:"-"`
	SMTPFromName                              *Secret `db:"smtp_from_name" json:"-"`
	SMTPRecipients                            *Secret `db:"smtp_recipients" json:"-"`
	SMTPHost                                  *Secret `db:"smtp_host" json:"-"`
	SMTPPort                                  *int64  `db:"smtp_port" json:"smtp_port"`
	SMTPEncryption                            *string `db:"smtp_encryption" json:"smtp_encryption"`
	SMTPUsername                              *Secret `db:"smtp_username" json:"-"`
	SMTPPassword                              *Secret `db:"smtp_password" json:"-"`
	SMTPTimeout                               *int64  `db:"smtp_timeout" json:"smtp_timeout"`
	ResendEnabled                             bool    `db:"resend_enabled" json:"resend_enabled"`
	ResendAPIKey                              *Secret `db:"resend_api_key" json:"-"`
	UseInstanceEmailSettings                  bool    `db:"use_instance_email_settings" json:"use_instance_email_settings"`
	DeploymentSuccessEmailNotifications       bool    `db:"deployment_success_email_notifications" json:"deployment_success_email_notifications"`
	DeploymentFailureEmailNotifications       bool    `db:"deployment_failure_email_notifications" json:"deployment_failure_email_notifications"`
	StatusChangeEmailNotifications            bool    `db:"status_change_email_notifications" json:"status_change_email_notifications"`
	BackupSuccessEmailNotifications           bool    `db:"backup_success_email_notifications" json:"backup_success_email_notifications"`
	BackupFailureEmailNotifications           bool    `db:"backup_failure_email_notifications" json:"backup_failure_email_notifications"`
	ScheduledTaskSuccessEmailNotifications    bool    `db:"scheduled_task_success_email_notifications" json:"scheduled_task_success_email_notifications"`
	ScheduledTaskFailureEmailNotifications    bool    `db:"scheduled_task_failure_email_notifications" json:"scheduled_task_failure_email_notifications"`
	DockerCleanupSuccessEmailNotifications    bool    `db:"docker_cleanup_success_email_notifications" json:"docker_cleanup_success_email_notifications"`
	DockerCleanupFailureEmailNotifications    bool    `db:"docker_cleanup_failure_email_notifications" json:"docker_cleanup_failure_email_notifications"`
	ServerDiskUsageEmailNotifications         bool    `db:"server_disk_usage_email_notifications" json:"server_disk_usage_email_notifications"`
	ServerReachableEmailNotifications         bool    `db:"server_reachable_email_notifications" json:"server_reachable_email_notifications"`
	ServerUnreachableEmailNotifications       bool    `db:"server_unreachable_email_notifications" json:"server_unreachable_email_notifications"`
	ServerPatchEmailNotifications             bool    `db:"server_patch_email_notifications" json:"server_patch_email_notifications"`
	TraefikOutdatedEmailNotifications         bool    `db:"traefik_outdated_email_notifications" json:"traefik_outdated_email_notifications"`
	SMTPEhloDomain                            *string `db:"smtp_ehlo_domain" json:"smtp_ehlo_domain"`
	RestartLimitReachedEmailNotifications     bool    `db:"restart_limit_reached_email_notifications" json:"restart_limit_reached_email_notifications"`
	FailureCount                              int64   `db:"failure_count" json:"failure_count"`
	DeploymentCommitDetailsEmailNotifications bool    `db:"deployment_commit_details_email_notifications" json:"deployment_commit_details_email_notifications"`
	ImageVulnerabilitiesEmailNotifications    bool    `db:"image_vulnerabilities_email_notifications" json:"image_vulnerabilities_email_notifications"`
	ServerAutoUpdateEmailNotifications        bool    `db:"server_auto_update_email_notifications" json:"server_auto_update_email_notifications"`
	SMTPServerName                            *string `db:"smtp_server_name" json:"smtp_server_name"`
	SMTPServers                               *Secret `db:"smtp_servers" json:"-"`
	ResendFromAddress                         *Secret `db:"resend_from_address" json:"-"`
	ResendFromName                            *Secret `db:"resend_from_name" json:"-"`
}

func (EmailNotificationSettings) TableName() string  { return "email_notification_settings" }
func (EmailNotificationSettings) RecordKind() string { return "email_notification_settings" }
