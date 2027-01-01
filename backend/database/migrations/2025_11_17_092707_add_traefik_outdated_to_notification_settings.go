package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikOutdatedToNotificationSettings(ctx context.Context) error {
	if err := addMissing(ctx, "discord_notification_settings", "traefik_outdated_discord_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_discord_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "slack_notification_settings", "traefik_outdated_slack_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_slack_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "webhook_notification_settings", "traefik_outdated_webhook_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_webhook_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "telegram_notification_settings", "traefik_outdated_telegram_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_telegram_notifications").Default(true)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "pushover_notification_settings", "traefik_outdated_pushover_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_pushover_notifications").Default(true)
	})
}
