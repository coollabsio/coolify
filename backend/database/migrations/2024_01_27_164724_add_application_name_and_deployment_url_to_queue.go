package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addApplicationNameAndDeploymentUrlToQueue(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("application_name").Nullable()
		table.String("server_name").Nullable()
		table.String("deployment_url").Nullable()
	})
}
