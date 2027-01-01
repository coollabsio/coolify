package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createEmailNotificationSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "email_notification_settings", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.Boolean("smtp_enabled").Default(false)
		table.Text("smtp_from_address").Nullable()
		table.Text("smtp_from_name").Nullable()
		table.Text("smtp_recipients").Nullable()
		table.Text("smtp_host").Nullable()
		table.Integer("smtp_port").Nullable()
		table.String("smtp_encryption").Nullable()
		table.Text("smtp_username").Nullable()
		table.Text("smtp_password").Nullable()
		table.Integer("smtp_timeout").Nullable()
		table.Boolean("resend_enabled").Default(false)
		table.Text("resend_api_key").Nullable()
		table.Boolean("use_instance_email_settings").Default(false)
		table.Boolean("deployment_success_email_notifications").Default(false)
		table.Boolean("deployment_failure_email_notifications").Default(true)
		table.Boolean("status_change_email_notifications").Default(false)
		table.Boolean("backup_success_email_notifications").Default(false)
		table.Boolean("backup_failure_email_notifications").Default(true)
		table.Boolean("scheduled_task_success_email_notifications").Default(false)
		table.Boolean("scheduled_task_failure_email_notifications").Default(true)
		table.Boolean("docker_cleanup_success_email_notifications").Default(false)
		table.Boolean("docker_cleanup_failure_email_notifications").Default(true)
		table.Boolean("server_disk_usage_email_notifications").Default(true)
		table.Boolean("server_reachable_email_notifications").Default(false)
		table.Boolean("server_unreachable_email_notifications").Default(true)
		table.Unique("team_id")
	})
}
