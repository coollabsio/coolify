package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBuildServerEnable(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_build_server_enabled").Default(false)
	})
}
