package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServiceApplicationsTable(ctx context.Context) error {
	return schema.Create(ctx, "service_applications", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("human_name").Nullable()
		table.Text("description").Nullable()
		table.String("fqdn").Nullable().Unique()
		table.Text("ports").Nullable()
		table.Text("exposes").Nullable()
		table.String("status").Default("exited")
		table.ForeignID("service_id")
		table.Timestamps()
	})
}
