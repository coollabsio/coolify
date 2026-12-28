package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDatabaseSelectionToBackups(ctx context.Context) error {
	if err := schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.Text("databases_to_backup").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.String("database_name").Nullable()
	})
}
