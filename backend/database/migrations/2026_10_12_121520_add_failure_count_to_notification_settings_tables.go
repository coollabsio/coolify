package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addFailureCountToNotificationSettingsTables(ctx context.Context) error {
	if err := addMissing(ctx, "email_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "discord_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "slack_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "telegram_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "pushover_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "webhook_notification_settings", "failure_count", func(table *schema.Blueprint) {
		table.Integer("failure_count").Default(0)
	})
}
