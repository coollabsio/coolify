package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addS3UploadedToScheduledDatabaseBackupExecutionsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.Boolean("s3_uploaded").Nullable()
	})
}
