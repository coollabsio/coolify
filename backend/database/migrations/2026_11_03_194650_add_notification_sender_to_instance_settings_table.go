package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNotificationSenderToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Text("notification_from_address").Nullable()
		table.Text("notification_from_name").Nullable()
	})
}
