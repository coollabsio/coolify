package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTimeoutToScheduledDatabaseBackupsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.Integer("timeout").Default(3600)
	})
}
