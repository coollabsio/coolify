package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addFailureTrackingToScheduledTasksTable(ctx context.Context) error {
	if err := addMissing(ctx, "scheduled_tasks", "consecutive_failures", func(table *schema.Blueprint) {
		table.Integer("consecutive_failures").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "scheduled_tasks", "failing_since", func(table *schema.Blueprint) {
		table.Timestamp("failing_since").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "scheduled_tasks", "disabled_reason", func(table *schema.Blueprint) {
		table.Text("disabled_reason").Nullable()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE scheduled_task_executions DROP CONSTRAINT IF EXISTS scheduled_task_executions_status_check`); err != nil {
		return err
	}
	return exec(ctx, `ALTER TABLE scheduled_task_executions ADD CONSTRAINT scheduled_task_executions_status_check CHECK (status IN ('success', 'failed', 'running', 'skipped'))`)
}
