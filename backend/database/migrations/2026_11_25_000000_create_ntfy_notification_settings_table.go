package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createNtfyNotificationSettingsTable(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, "ntfy_notification_settings"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "ntfy_notification_settings", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignID("team_id").Constrained().CascadeOnDelete()
			table.Boolean("ntfy_enabled").Default(false)
			table.Text("ntfy_url").Nullable()
			table.Text("ntfy_topic").Nullable()
			table.Text("ntfy_token").Nullable()
			table.Text("ntfy_username").Nullable()
			table.Text("ntfy_password").Nullable()
			table.String("ntfy_auth_method").Default("basic")
			table.SmallInteger("ntfy_priority_success_events").Default(2)
			table.SmallInteger("ntfy_priority_info_events").Default(3)
			table.SmallInteger("ntfy_priority_warning_events").Default(4)
			table.SmallInteger("ntfy_priority_error_events").Default(5)
			table.Boolean("deployment_success_ntfy_notifications").Default(false)
			table.Boolean("deployment_failure_ntfy_notifications").Default(true)
			table.Boolean("status_change_ntfy_notifications").Default(false)
			table.Boolean("restart_limit_reached_ntfy_notifications").Default(true)
			table.Boolean("backup_success_ntfy_notifications").Default(false)
			table.Boolean("backup_failure_ntfy_notifications").Default(true)
			table.Boolean("scheduled_task_success_ntfy_notifications").Default(false)
			table.Boolean("scheduled_task_failure_ntfy_notifications").Default(true)
			table.Boolean("docker_cleanup_success_ntfy_notifications").Default(false)
			table.Boolean("docker_cleanup_failure_ntfy_notifications").Default(true)
			table.Boolean("server_disk_usage_ntfy_notifications").Default(true)
			table.Boolean("server_reachable_ntfy_notifications").Default(false)
			table.Boolean("server_unreachable_ntfy_notifications").Default(true)
			table.Boolean("server_patch_ntfy_notifications").Default(false)
			table.Boolean("server_auto_update_ntfy_notifications").Default(true)
			table.Boolean("traefik_outdated_ntfy_notifications").Default(true)
			table.Boolean("image_vulnerabilities_ntfy_notifications").Default(false)
			table.Unique("team_id")
		}); err != nil {
			return err
		}
	}
	return exec(ctx, `insert into "ntfy_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing`)
}
