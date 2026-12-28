package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomDockerBuildOptionsToApplicationsTable(ctx context.Context) error {
	return addMissing(ctx, "applications", "custom_docker_build_options", func(table *schema.Blueprint) {
		table.Text("custom_docker_build_options").Nullable()
	})
}
