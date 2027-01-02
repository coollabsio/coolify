package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHighDiskUsageNotification(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Boolean("high_disk_usage_notification_sent").Default(false)
		table.RenameColumn("unreachable_email_sent", "unreachable_notification_sent")
	})
}
