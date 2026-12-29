package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addFinishedAtToExecutionsTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Timestamp("finished_at").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.Timestamp("finished_at").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_task_executions", func(table *schema.Blueprint) {
		table.Timestamp("finished_at").Nullable()
	})
}
