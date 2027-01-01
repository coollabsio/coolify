package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createProxyConfigurationVersionsTable(ctx context.Context) error {
	return schema.Create(ctx, "proxy_configuration_versions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.Text("configuration")
		table.String("hash")
		table.String("source")
		table.ForeignID("user_id").Nullable().Constrained().NullOnDelete()
		table.Timestamp("applied_at").Nullable()
		table.Timestamps()
		table.Index("server_id", "created_at")
	})
}
