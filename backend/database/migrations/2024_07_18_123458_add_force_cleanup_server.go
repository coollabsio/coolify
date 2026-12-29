package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addForceCleanupServer(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_force_cleanup_enabled").Default(false)
	})
}
