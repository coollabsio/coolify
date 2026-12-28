package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPostDeploymentToApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("post_deployment_command").Nullable()
		table.String("post_deployment_command_container").Nullable()
		table.String("pre_deployment_command").Nullable()
		table.String("pre_deployment_command_container").Nullable()
	})
}
