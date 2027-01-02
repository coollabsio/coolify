package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsTerminalApiEnabledToTeamsTable(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("is_terminal_api_enabled").Default(false)
	})
}
