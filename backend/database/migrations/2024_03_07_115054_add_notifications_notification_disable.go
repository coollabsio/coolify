package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNotificationsNotificationDisable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("is_notification_notifications_enabled").Default(true)
	})
}
