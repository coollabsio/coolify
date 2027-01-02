package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledDatabaseBackupsTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.ID()
		table.Text("description").Nullable()
		table.String("uuid").Unique()
		table.Boolean("enabled").Default(true)
		table.Boolean("save_s3").Default(true)
		table.String("frequency")
		table.Integer("number_of_backups_locally").Default(7)
		table.String("database_type")
		table.ForeignID("database_id")
		table.ForeignID("s3_storage_id").Nullable()
		table.ForeignID("team_id")
		table.Timestamps()
		table.Index("database_type", "database_id")
	})
}
