package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDisableLocalBackupToScheduledDatabaseBackupsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.Boolean("disable_local_backup").Default(false)
	})
}
