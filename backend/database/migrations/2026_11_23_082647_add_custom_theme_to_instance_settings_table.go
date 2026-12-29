package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomThemeToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("custom_theme").Nullable()
	})
}
