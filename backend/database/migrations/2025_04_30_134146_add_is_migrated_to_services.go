package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsMigratedToServices(ctx context.Context) error {
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_migrated").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Boolean("is_migrated").Default(false)
		table.String("custom_type").Nullable()
	})
}
