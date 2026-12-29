package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createApplicationSettingsIsPreserveRepositoryEnabled(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_preserve_repository_enabled").Default(false)
	})
}
