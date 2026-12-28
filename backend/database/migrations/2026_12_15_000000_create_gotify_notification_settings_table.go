package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGotifyNotificationSettingsTable(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, "gotify_notification_settings"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "gotify_notification_settings", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignID("team_id").Constrained().CascadeOnDelete()
			table.Boolean("gotify_enabled").Default(false)
			table.Text("gotify_url").Nullable()
			table.Text("gotify_token").Nullable()
			table.Boolean("deployment_success_gotify_notifications").Default(false)
			table.Boolean("deployment_failure_gotify_notifications").Default(true)
			table.Boolean("status_change_gotify_notifications").Default(false)
			table.Boolean("restart_limit_reached_gotify_notifications").Default(true)
			table.Boolean("backup_success_gotify_notifications").Default(false)
			table.Boolean("backup_failure_gotify_notifications").Default(true)
			table.Boolean("scheduled_task_success_gotify_notifications").Default(false)
			table.Boolean("scheduled_task_failure_gotify_notifications").Default(true)
			table.Boolean("docker_cleanup_success_gotify_notifications").Default(false)
			table.Boolean("docker_cleanup_failure_gotify_notifications").Default(true)
			table.Boolean("server_disk_usage_gotify_notifications").Default(true)
			table.Boolean("server_reachable_gotify_notifications").Default(false)
			table.Boolean("server_unreachable_gotify_notifications").Default(true)
			table.Boolean("server_patch_gotify_notifications").Default(false)
			table.Boolean("server_auto_update_gotify_notifications").Default(true)
			table.Boolean("traefik_outdated_gotify_notifications").Default(true)
			table.Boolean("image_vulnerabilities_gotify_notifications").Default(false)
			table.Integer("failure_count").Default(0)
			table.Unique("team_id")
		}); err != nil {
			return err
		}
	}
	return exec(ctx, `insert into "gotify_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing`)
}
