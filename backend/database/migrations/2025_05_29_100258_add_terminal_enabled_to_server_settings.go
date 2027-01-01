package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTerminalEnabledToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_terminal_enabled").Default(true)
	})
}
