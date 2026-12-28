package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsMcpServerEnabledToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_mcp_server_enabled").Default(false)
	})
}
