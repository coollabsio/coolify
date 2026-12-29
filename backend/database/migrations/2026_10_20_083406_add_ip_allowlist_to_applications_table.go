package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIpAllowlistToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("ip_allowlist").Nullable()
	})
}
