package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBuildCacheSettingsToApplicationSettings(ctx context.Context) error {
	if err := addMissing(ctx, "application_settings", "inject_build_args_to_dockerfile", func(table *schema.Blueprint) {
		table.Boolean("inject_build_args_to_dockerfile").Default(true)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "application_settings", "include_source_commit_in_build", func(table *schema.Blueprint) {
		table.Boolean("include_source_commit_in_build").Default(false)
	})
}
