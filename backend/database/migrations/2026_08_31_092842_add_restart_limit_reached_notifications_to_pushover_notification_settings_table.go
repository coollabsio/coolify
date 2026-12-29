package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToPushoverNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "pushover_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_pushover_notifications").Default(true)
	})
}
