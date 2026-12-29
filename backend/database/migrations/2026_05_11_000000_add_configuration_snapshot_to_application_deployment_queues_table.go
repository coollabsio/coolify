package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addConfigurationSnapshotToApplicationDeploymentQueuesTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("configuration_hash").Nullable()
		table.JSON("configuration_snapshot").Nullable()
		table.JSON("configuration_diff").Nullable()
	})
}
