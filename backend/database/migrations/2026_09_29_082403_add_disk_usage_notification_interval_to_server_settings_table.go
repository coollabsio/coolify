package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDiskUsageNotificationIntervalToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("server_disk_usage_notification_interval_hours").Default(24)
	})
}
