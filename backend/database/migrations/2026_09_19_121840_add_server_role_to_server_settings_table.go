package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerRoleToServerSettingsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("server_role").Nullable().Default("both")
	}); err != nil {
		return err
	}
	return exec(ctx, `update "server_settings" set "server_role" = 'build' where "is_build_server" = true`)
}
