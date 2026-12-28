package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addParentDeploymentUuidToApplicationDeploymentQueuesTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("parent_deployment_uuid").Nullable().Index()
	})
}
