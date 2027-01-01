package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSlackNotificationSettingsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "slack_notification_settings", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.Boolean("slack_enabled").Default(false)
		table.Text("slack_webhook_url").Nullable()
		table.Boolean("deployment_success_slack_notifications").Default(false)
		table.Boolean("deployment_failure_slack_notifications").Default(true)
		table.Boolean("status_change_slack_notifications").Default(false)
		table.Boolean("backup_success_slack_notifications").Default(false)
		table.Boolean("backup_failure_slack_notifications").Default(true)
		table.Boolean("scheduled_task_success_slack_notifications").Default(false)
		table.Boolean("scheduled_task_failure_slack_notifications").Default(true)
		table.Boolean("docker_cleanup_success_slack_notifications").Default(false)
		table.Boolean("docker_cleanup_failure_slack_notifications").Default(true)
		table.Boolean("server_disk_usage_slack_notifications").Default(true)
		table.Boolean("server_reachable_slack_notifications").Default(false)
		table.Boolean("server_unreachable_slack_notifications").Default(true)
		table.Unique("team_id")
	}); err != nil {
		return err
	}
	return exec(ctx, `insert into "slack_notification_settings" ("team_id") select "id" from "teams" order by "id"`)
}
