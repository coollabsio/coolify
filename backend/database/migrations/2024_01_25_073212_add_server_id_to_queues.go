package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerIdToQueues(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Integer("server_id").Nullable()
	})
}
