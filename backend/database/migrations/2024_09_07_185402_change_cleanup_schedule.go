package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeCleanupSchedule(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("docker_cleanup_frequency").Default("0 0 * * *").Change()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "server_settings" set "docker_cleanup_frequency" = '0 0 * * *', "updated_at" = date_trunc('second', now()) where "force_docker_cleanup" = true and "docker_cleanup_frequency" = '*/10 * * * *'`)
}
