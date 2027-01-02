package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPushoverNotificationSettingsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "pushover_notification_settings", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.Boolean("pushover_enabled").Default(false)
		table.Text("pushover_user_key").Nullable()
		table.Text("pushover_api_token").Nullable()
		table.Boolean("deployment_success_pushover_notifications").Default(false)
		table.Boolean("deployment_failure_pushover_notifications").Default(true)
		table.Boolean("status_change_pushover_notifications").Default(false)
		table.Boolean("backup_success_pushover_notifications").Default(false)
		table.Boolean("backup_failure_pushover_notifications").Default(true)
		table.Boolean("scheduled_task_success_pushover_notifications").Default(false)
		table.Boolean("scheduled_task_failure_pushover_notifications").Default(true)
		table.Boolean("docker_cleanup_success_pushover_notifications").Default(false)
		table.Boolean("docker_cleanup_failure_pushover_notifications").Default(true)
		table.Boolean("server_disk_usage_pushover_notifications").Default(true)
		table.Boolean("server_reachable_pushover_notifications").Default(false)
		table.Boolean("server_unreachable_pushover_notifications").Default(true)
		table.Unique("team_id")
	}); err != nil {
		return err
	}
	return exec(ctx, `insert into "pushover_notification_settings" ("team_id") select "id" from "teams" order by "id"`)
}
