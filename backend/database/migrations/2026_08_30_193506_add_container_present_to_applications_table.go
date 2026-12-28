package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addContainerPresentToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("container_present").Nullable()
	})
}
