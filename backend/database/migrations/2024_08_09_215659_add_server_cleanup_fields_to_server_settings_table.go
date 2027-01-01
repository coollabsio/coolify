package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerCleanupFieldsToServerSettingsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("force_docker_cleanup").Default(false)
		table.String("docker_cleanup_frequency").Default("*/10 * * * *")
		table.Integer("docker_cleanup_threshold").Default(80)
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "server_settings" set "force_docker_cleanup" = "is_force_cleanup_enabled", "docker_cleanup_threshold" = "cleanup_after_percentage", "updated_at" = date_trunc('second', now())`); err != nil {
		return err
	}
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.DropColumn("cleanup_after_percentage", "is_force_cleanup_enabled")
	})
}
