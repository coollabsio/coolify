package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsMcpServerEnabledToTeamsTable(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("is_mcp_server_enabled").Default(true)
	})
}
