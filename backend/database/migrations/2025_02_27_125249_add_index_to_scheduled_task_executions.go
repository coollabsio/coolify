package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIndexToScheduledTaskExecutions(ctx context.Context) error {
	if err := schema.Alter(ctx, "scheduled_task_executions", func(table *schema.Blueprint) {
		table.Index("scheduled_task_id", "created_at").Name("scheduled_task_executions_task_id_created_at_index")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.Index("scheduled_database_backup_id", "created_at").Name("scheduled_db_backup_executions_backup_id_created_at_index")
	})
}
