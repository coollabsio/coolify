package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNetworkAliasesToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("custom_network_aliases").Nullable()
	})
}
