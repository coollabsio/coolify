package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerPatchNotifications(ctx context.Context) error {
	if err := schema.Alter(ctx, "email_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("server_patch_email_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "discord_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("server_patch_discord_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "telegram_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("server_patch_telegram_notifications").Default(true)
		table.String("telegram_notifications_server_patch_thread_id").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "slack_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("server_patch_slack_notifications").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "pushover_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("server_patch_pushover_notifications").Default(true)
	})
}
