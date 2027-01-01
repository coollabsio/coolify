package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBuildServerSentinelToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_build_server_sentinel_enabled").Default(false)
	})
}
