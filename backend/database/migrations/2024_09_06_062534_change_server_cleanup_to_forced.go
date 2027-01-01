package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeServerCleanupToForced(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("force_docker_cleanup").Default(true).Change()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "server_settings" set "force_docker_cleanup" = true, "docker_cleanup_frequency" = '*/10 * * * *', "updated_at" = date_trunc('second', now()) where "force_docker_cleanup" = false`)
}
