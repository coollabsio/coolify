package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTelegramNotificationSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "telegram_notification_settings", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.Boolean("telegram_enabled").Default(false)
		table.Text("telegram_token").Nullable()
		table.Text("telegram_chat_id").Nullable()
		table.Boolean("deployment_success_telegram_notifications").Default(false)
		table.Boolean("deployment_failure_telegram_notifications").Default(true)
		table.Boolean("status_change_telegram_notifications").Default(false)
		table.Boolean("backup_success_telegram_notifications").Default(false)
		table.Boolean("backup_failure_telegram_notifications").Default(true)
		table.Boolean("scheduled_task_success_telegram_notifications").Default(false)
		table.Boolean("scheduled_task_failure_telegram_notifications").Default(true)
		table.Boolean("docker_cleanup_success_telegram_notifications").Default(false)
		table.Boolean("docker_cleanup_failure_telegram_notifications").Default(true)
		table.Boolean("server_disk_usage_telegram_notifications").Default(true)
		table.Boolean("server_reachable_telegram_notifications").Default(false)
		table.Boolean("server_unreachable_telegram_notifications").Default(true)
		table.Text("telegram_notifications_deployment_success_thread_id").Nullable()
		table.Text("telegram_notifications_deployment_failure_thread_id").Nullable()
		table.Text("telegram_notifications_status_change_thread_id").Nullable()
		table.Text("telegram_notifications_backup_success_thread_id").Nullable()
		table.Text("telegram_notifications_backup_failure_thread_id").Nullable()
		table.Text("telegram_notifications_scheduled_task_success_thread_id").Nullable()
		table.Text("telegram_notifications_scheduled_task_failure_thread_id").Nullable()
		table.Text("telegram_notifications_docker_cleanup_success_thread_id").Nullable()
		table.Text("telegram_notifications_docker_cleanup_failure_thread_id").Nullable()
		table.Text("telegram_notifications_server_disk_usage_thread_id").Nullable()
		table.Text("telegram_notifications_server_reachable_thread_id").Nullable()
		table.Text("telegram_notifications_server_unreachable_thread_id").Nullable()
		table.Unique("team_id")
	})
}
