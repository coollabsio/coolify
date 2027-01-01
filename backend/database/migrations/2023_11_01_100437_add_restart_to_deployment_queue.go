package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartToDeploymentQueue(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Boolean("restart_only").Default(false)
	})
}
