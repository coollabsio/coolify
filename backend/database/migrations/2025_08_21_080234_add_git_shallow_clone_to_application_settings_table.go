package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGitShallowCloneToApplicationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_git_shallow_clone_enabled").Default(true)
	})
}
