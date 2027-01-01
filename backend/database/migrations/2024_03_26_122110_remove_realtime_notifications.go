package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeRealtimeNotifications(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.DropColumn("is_notification_realtime_enabled")
	})
}
