package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToTelegramNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "telegram_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_telegram_notifications").Default(true)
		table.Text("telegram_notifications_restart_limit_reached_thread_id").Nullable()
	})
}
