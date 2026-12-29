package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func useApplicationDeploymentQueuesAsActivity(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Text("logs").Nullable()
		table.String("current_process_id").Nullable()
	})
}
