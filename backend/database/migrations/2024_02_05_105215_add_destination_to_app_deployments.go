package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDestinationToAppDeployments(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("destination_id").Nullable()
	})
}
