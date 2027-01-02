package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addEnvSortingToggle(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_env_sorting_enabled").Default(true)
	})
}
