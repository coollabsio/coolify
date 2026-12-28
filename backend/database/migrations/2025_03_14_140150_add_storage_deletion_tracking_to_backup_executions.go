package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStorageDeletionTrackingToBackupExecutions(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.Boolean("local_storage_deleted").Default(false)
		table.Boolean("s3_storage_deleted").Default(false)
	})
}
