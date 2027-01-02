package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServiceDatabasesTable(ctx context.Context) error {
	return schema.Create(ctx, "service_databases", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("human_name").Nullable()
		table.Text("description").Nullable()
		table.Text("ports").Nullable()
		table.Text("exposes").Nullable()
		table.String("status").Default("exited")
		table.ForeignID("service_id")
		table.Timestamps()
	})
}
