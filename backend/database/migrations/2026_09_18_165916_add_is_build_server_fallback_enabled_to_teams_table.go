package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsBuildServerFallbackEnabledToTeamsTable(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("is_build_server_fallback_enabled").Default(true)
	})
}
