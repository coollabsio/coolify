package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledTaskExecutionsTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_task_executions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Enum("status", "success", "failed", "running").Default("running")
		table.Text("message").Nullable()
		table.ForeignID("scheduled_task_id")
		table.Timestamps()
	})
}
