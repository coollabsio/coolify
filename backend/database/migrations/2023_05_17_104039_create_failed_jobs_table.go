package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createFailedJobsTable(ctx context.Context) error {
	return schema.Create(ctx, "failed_jobs", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Text("connection")
		table.Text("queue")
		table.Text("payload")
		table.Text("exception")
		table.Timestamp("failed_at").UseCurrent()
	})
}
