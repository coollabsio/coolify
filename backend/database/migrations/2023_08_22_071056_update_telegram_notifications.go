package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateTelegramNotifications(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Text("telegram_notifications_test_message_thread_id").Nullable()
		table.Text("telegram_notifications_deployments_message_thread_id").Nullable()
		table.Text("telegram_notifications_status_changes_message_thread_id").Nullable()
		table.Text("telegram_notifications_database_backups_message_thread_id").Nullable()
	})
}
