package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDisableBuildCacheAdvancedOption(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("disable_build_cache").Default(false)
	})
}
