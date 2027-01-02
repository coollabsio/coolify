package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomDockerRunOptions(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("custom_docker_run_options").Nullable()
	})
}
