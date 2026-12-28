package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addMaintenanceModeToApplicationsAndServicesTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("is_maintenance_enabled").Default(false)
		table.Text("maintenance_page").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.Boolean("is_maintenance_enabled").Default(false)
		table.Text("maintenance_page").Nullable()
	})
}
