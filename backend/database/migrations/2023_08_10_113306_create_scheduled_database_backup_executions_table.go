package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledDatabaseBackupExecutionsTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Enum("status", "success", "failed", "running").Default("running")
		table.Text("message").Nullable()
		table.Text("size").Nullable()
		table.Text("filename").Nullable()
		table.ForeignID("scheduled_database_backup_id")
		table.Timestamps()
	})
}
