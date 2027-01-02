package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createWebhookNotificationSettingsTable(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, "webhook_notification_settings"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "webhook_notification_settings", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignID("team_id").Constrained().CascadeOnDelete()
			table.Boolean("webhook_enabled").Default(false)
			table.Text("webhook_url").Nullable()
			table.Boolean("deployment_success_webhook_notifications").Default(false)
			table.Boolean("deployment_failure_webhook_notifications").Default(true)
			table.Boolean("status_change_webhook_notifications").Default(false)
			table.Boolean("backup_success_webhook_notifications").Default(false)
			table.Boolean("backup_failure_webhook_notifications").Default(true)
			table.Boolean("scheduled_task_success_webhook_notifications").Default(false)
			table.Boolean("scheduled_task_failure_webhook_notifications").Default(true)
			table.Boolean("docker_cleanup_success_webhook_notifications").Default(false)
			table.Boolean("docker_cleanup_failure_webhook_notifications").Default(true)
			table.Boolean("server_disk_usage_webhook_notifications").Default(true)
			table.Boolean("server_reachable_webhook_notifications").Default(false)
			table.Boolean("server_unreachable_webhook_notifications").Default(true)
			table.Boolean("server_patch_webhook_notifications").Default(false)
			table.Boolean("traefik_outdated_webhook_notifications").Default(true)
			table.Unique("team_id")
		}); err != nil {
			return err
		}
	}
	return exec(ctx, `insert into "webhook_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing`)
}
