package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAdvancedOptionsToCleanupOptionsToServersSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("delete_unused_volumes").Default(false)
		table.Boolean("delete_unused_networks").Default(false)
	})
}
