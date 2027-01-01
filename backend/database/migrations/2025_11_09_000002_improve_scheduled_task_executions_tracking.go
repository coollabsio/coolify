package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func improveScheduledTaskExecutionsTracking(ctx context.Context) error {
	if err := addMissing(ctx, "scheduled_task_executions", "started_at", func(table *schema.Blueprint) {
		table.Timestamp("started_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "scheduled_task_executions", "retry_count", func(table *schema.Blueprint) {
		table.Integer("retry_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "scheduled_task_executions", "duration", func(table *schema.Blueprint) {
		table.Decimal("duration", 10, 2).Nullable().Comment("Duration in seconds")
	}); err != nil {
		return err
	}
	return addMissing(ctx, "scheduled_task_executions", "error_details", func(table *schema.Blueprint) {
		table.Text("error_details").Nullable()
	})
}
