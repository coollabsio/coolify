package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func migrateTelegramNotificationSettingsFromTeamsTable(ctx context.Context) error {
	if err := exec(ctx, `
insert into "telegram_notification_settings" (
    "team_id",
    "telegram_enabled",
    "telegram_token",
    "telegram_chat_id",
    "deployment_success_telegram_notifications",
    "deployment_failure_telegram_notifications",
    "backup_success_telegram_notifications",
    "backup_failure_telegram_notifications",
    "scheduled_task_success_telegram_notifications",
    "scheduled_task_failure_telegram_notifications",
    "status_change_telegram_notifications",
    "server_disk_usage_telegram_notifications",
    "telegram_notifications_deployment_success_thread_id",
    "telegram_notifications_deployment_failure_thread_id",
    "telegram_notifications_backup_success_thread_id",
    "telegram_notifications_backup_failure_thread_id",
    "telegram_notifications_scheduled_task_success_thread_id",
    "telegram_notifications_scheduled_task_failure_thread_id",
    "telegram_notifications_status_change_thread_id"
)
select
    "id",
    coalesce("telegram_enabled", false),
    "telegram_token",
    "telegram_chat_id",
    coalesce("telegram_notifications_deployments", false),
    coalesce("telegram_notifications_deployments", true),
    coalesce("telegram_notifications_database_backups", false),
    coalesce("telegram_notifications_database_backups", true),
    coalesce("telegram_notifications_scheduled_tasks", false),
    coalesce("telegram_notifications_scheduled_tasks", true),
    coalesce("telegram_notifications_status_changes", false),
    coalesce("telegram_notifications_server_disk_usage", true),
    "telegram_notifications_deployments_message_thread_id",
    "telegram_notifications_deployments_message_thread_id",
    "telegram_notifications_database_backups_message_thread_id",
    "telegram_notifications_database_backups_message_thread_id",
    "telegram_notifications_scheduled_tasks_thread_id",
    "telegram_notifications_scheduled_tasks_thread_id",
    "telegram_notifications_status_changes_message_thread_id"
from "teams" order by "id"
`); err != nil {
		return err
	}
	if err := encryptColumns("telegram_notification_settings", "telegram_token", "telegram_chat_id",
		"telegram_notifications_deployment_success_thread_id", "telegram_notifications_deployment_failure_thread_id",
		"telegram_notifications_backup_success_thread_id", "telegram_notifications_backup_failure_thread_id",
		"telegram_notifications_scheduled_task_success_thread_id", "telegram_notifications_scheduled_task_failure_thread_id",
		"telegram_notifications_status_change_thread_id")(newRun(ctx)); err != nil {
		return err
	}
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.DropColumn("telegram_enabled", "telegram_token", "telegram_chat_id", "telegram_notifications_test", "telegram_notifications_deployments", "telegram_notifications_status_changes", "telegram_notifications_database_backups", "telegram_notifications_scheduled_tasks", "telegram_notifications_server_disk_usage", "telegram_notifications_test_message_thread_id", "telegram_notifications_deployments_message_thread_id", "telegram_notifications_status_changes_message_thread_id", "telegram_notifications_database_backups_message_thread_id", "telegram_notifications_scheduled_tasks_thread_id")
	})
}
