package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createDiscordNotificationSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "discord_notification_settings", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.Boolean("discord_enabled").Default(false)
		table.Text("discord_webhook_url").Nullable()
		table.Boolean("deployment_success_discord_notifications").Default(false)
		table.Boolean("deployment_failure_discord_notifications").Default(true)
		table.Boolean("status_change_discord_notifications").Default(false)
		table.Boolean("backup_success_discord_notifications").Default(false)
		table.Boolean("backup_failure_discord_notifications").Default(true)
		table.Boolean("scheduled_task_success_discord_notifications").Default(false)
		table.Boolean("scheduled_task_failure_discord_notifications").Default(true)
		table.Boolean("docker_cleanup_success_discord_notifications").Default(false)
		table.Boolean("docker_cleanup_failure_discord_notifications").Default(true)
		table.Boolean("server_disk_usage_discord_notifications").Default(true)
		table.Boolean("server_reachable_discord_notifications").Default(false)
		table.Boolean("server_unreachable_discord_notifications").Default(true)
		table.Unique("team_id")
	})
}
