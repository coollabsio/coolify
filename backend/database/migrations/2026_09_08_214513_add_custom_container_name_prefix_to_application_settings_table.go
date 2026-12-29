package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomContainerNamePrefixToApplicationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.String("custom_container_name_prefix").Nullable()
	})
}
