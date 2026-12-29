package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsSentinelDebugEnabledToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_sentinel_debug_enabled").Default(false)
	})
}
