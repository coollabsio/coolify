package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerAutoUpdateNotifications(ctx context.Context) error {
	if err := addMissing(ctx, "email_notification_settings", "server_auto_update_email_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_email_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "discord_notification_settings", "server_auto_update_discord_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_discord_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "slack_notification_settings", "server_auto_update_slack_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_slack_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "telegram_notification_settings", "server_auto_update_telegram_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_telegram_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "pushover_notification_settings", "server_auto_update_pushover_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_pushover_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "webhook_notification_settings", "server_auto_update_webhook_notifications", func(table *schema.Blueprint) {
		table.Boolean("server_auto_update_webhook_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "telegram_notification_settings", "telegram_notifications_server_auto_update_thread_id", func(table *schema.Blueprint) {
		table.Text("telegram_notifications_server_auto_update_thread_id").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "server_settings", "auto_security_updates_last_run", func(table *schema.Blueprint) {
		table.JSON("auto_security_updates_last_run").Nullable()
	})
}
