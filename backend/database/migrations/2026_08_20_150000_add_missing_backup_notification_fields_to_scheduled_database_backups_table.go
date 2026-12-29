package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addMissingBackupNotificationFieldsToScheduledDatabaseBackupsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.Integer("missing_backup_notification_days").Default(0)
		table.Timestamp("missing_backup_notification_sent_at").Nullable()
		table.Timestamp("last_execution_at").Nullable()
	})
}
