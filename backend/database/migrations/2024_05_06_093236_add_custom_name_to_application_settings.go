package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomNameToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.String("custom_internal_name").Nullable()
	})
}
