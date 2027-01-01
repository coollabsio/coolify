package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsWireNavigateEnabledToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_wire_navigate_enabled").Default(true)
	})
}
