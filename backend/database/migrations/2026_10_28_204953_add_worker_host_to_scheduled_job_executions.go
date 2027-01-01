package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addWorkerHostToScheduledJobExecutions(ctx context.Context) error {
	if err := schema.Alter(ctx, "scheduled_task_executions", func(table *schema.Blueprint) {
		table.String("worker_host").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.String("worker_host").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_volume_backup_executions", func(table *schema.Blueprint) {
		table.String("worker_host").Nullable()
	})
}
