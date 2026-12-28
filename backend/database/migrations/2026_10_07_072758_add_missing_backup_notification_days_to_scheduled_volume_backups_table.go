package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addMissingBackupNotificationDaysToScheduledVolumeBackupsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_volume_backups", func(table *schema.Blueprint) {
		table.Integer("missing_backup_notification_days").Default(0)
	})
}
