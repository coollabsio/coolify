package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomDockerComposeStartCommand(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("docker_compose_custom_start_command").Nullable()
		table.String("docker_compose_custom_build_command").Nullable()
	})
}
