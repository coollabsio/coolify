package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTimeoutToScheduledTasksTable(ctx context.Context) error {
	return addMissing(ctx, "scheduled_tasks", "timeout", func(table *schema.Blueprint) {
		table.Integer("timeout").Default(300)
	})
}
