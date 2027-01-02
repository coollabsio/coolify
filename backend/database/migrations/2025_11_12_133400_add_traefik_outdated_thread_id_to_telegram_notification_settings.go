package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikOutdatedThreadIdToTelegramNotificationSettings(ctx context.Context) error {
	return addMissing(ctx, "telegram_notification_settings", "telegram_notifications_traefik_outdated_thread_id", func(table *schema.Blueprint) {
		table.Text("telegram_notifications_traefik_outdated_thread_id").Nullable()
	})
}
