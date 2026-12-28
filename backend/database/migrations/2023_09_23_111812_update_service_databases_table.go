package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServiceDatabasesTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Boolean("exclude_from_status").Default(false)
		table.String("image").Nullable()
	})
}
