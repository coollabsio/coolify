package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRollbackQueues(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Boolean("rollback").Default(false)
	})
}
