package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createDockerCleanupExecutionsTable(ctx context.Context) error {
	return schema.Create(ctx, "docker_cleanup_executions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Enum("status", "success", "failed", "running").Default("running")
		table.Text("message").Nullable()
		table.JSON("cleanup_log").Nullable()
		table.ForeignID("server_id")
		table.Timestamps()
		table.Timestamp("finished_at").Nullable()
	})
}
