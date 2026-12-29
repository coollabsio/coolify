package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerDiskUsageNotification(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("discord_notifications_server_disk_usage").Default(true)
		table.Boolean("smtp_notifications_server_disk_usage").Default(true)
		table.Boolean("telegram_notifications_server_disk_usage").Default(true)
	})
}
