package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBuildServerIdToDeploymentQueue(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Integer("build_server_id").Nullable()
	})
}
