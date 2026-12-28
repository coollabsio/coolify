package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToWebhookNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "webhook_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_webhook_notifications").Default(true)
	})
}
