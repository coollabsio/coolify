package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerDiskUsageThreshold(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("server_disk_usage_notification_threshold").Default(80)
	})
}
