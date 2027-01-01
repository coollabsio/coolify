package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func migrateEmailNotificationSettingsFromTeamsTable(ctx context.Context) error {
	if err := exec(ctx, `
insert into "email_notification_settings" (
    "team_id",
    "smtp_enabled",
    "smtp_from_address",
    "smtp_from_name",
    "smtp_recipients",
    "smtp_host",
    "smtp_port",
    "smtp_encryption",
    "smtp_username",
    "smtp_password",
    "smtp_timeout",
    "use_instance_email_settings",
    "resend_enabled",
    "resend_api_key",
    "deployment_success_email_notifications",
    "deployment_failure_email_notifications",
    "backup_success_email_notifications",
    "backup_failure_email_notifications",
    "scheduled_task_success_email_notifications",
    "scheduled_task_failure_email_notifications",
    "status_change_email_notifications",
    "server_disk_usage_email_notifications"
)
select
    "id",
    coalesce("smtp_enabled", false),
    "smtp_from_address",
    "smtp_from_name",
    "smtp_recipients",
    "smtp_host",
    "smtp_port",
    "smtp_encryption",
    "smtp_username",
    "smtp_password",
    "smtp_timeout",
    coalesce("use_instance_email_settings", false),
    coalesce("resend_enabled", false),
    "resend_api_key",
    coalesce("smtp_notifications_deployments", false),
    coalesce("smtp_notifications_deployments", true),
    coalesce("smtp_notifications_database_backups", false),
    coalesce("smtp_notifications_database_backups", true),
    coalesce("smtp_notifications_scheduled_tasks", false),
    coalesce("smtp_notifications_scheduled_tasks", true),
    coalesce("smtp_notifications_status_changes", false),
    coalesce("smtp_notifications_server_disk_usage", true)
from "teams" order by "id"
`); err != nil {
		return err
	}
	if err := encryptColumns("email_notification_settings", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host", "smtp_username")(newRun(ctx)); err != nil {
		return err
	}
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.DropColumn("smtp_enabled", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host", "smtp_port", "smtp_encryption", "smtp_username", "smtp_password", "smtp_timeout", "use_instance_email_settings", "resend_enabled", "resend_api_key", "smtp_notifications_test", "smtp_notifications_deployments", "smtp_notifications_database_backups", "smtp_notifications_scheduled_tasks", "smtp_notifications_status_changes", "smtp_notifications_server_disk_usage")
	})
}
