package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsMcpToApplicationDeploymentQueuesTable(ctx context.Context) error {
	return addMissing(ctx, "application_deployment_queues", "is_mcp", func(table *schema.Blueprint) {
		table.Boolean("is_mcp").Default(false)
	})
}
