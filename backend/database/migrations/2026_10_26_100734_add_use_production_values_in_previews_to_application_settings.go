package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUseProductionValuesInPreviewsToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("use_production_values_in_previews").Default(true)
	})
}
