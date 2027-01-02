package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removePopupNotifications(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.DropColumn("is_notification_sponsorship_enabled", "is_notification_notifications_enabled")
	})
}
