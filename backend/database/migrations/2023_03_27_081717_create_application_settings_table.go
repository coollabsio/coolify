package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createApplicationSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "application_settings", func(table *schema.Blueprint) {
		table.ID()
		table.Boolean("is_static").Default(false)
		table.Boolean("is_git_submodules_enabled").Default(true)
		table.Boolean("is_git_lfs_enabled").Default(true)
		table.Boolean("is_auto_deploy_enabled").Default(true)
		table.Boolean("is_force_https_enabled").Default(true)
		table.Boolean("is_debug_enabled").Default(false)
		table.Boolean("is_preview_deployments_enabled").Default(false)
		table.ForeignID("application_id")
		table.Timestamps()
	})
}
