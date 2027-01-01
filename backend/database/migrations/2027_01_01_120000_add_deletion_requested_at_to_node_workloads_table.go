package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDeletionRequestedAtToNodeWorkloadsTable(ctx context.Context) error {
	return schema.Alter(ctx, "node_workloads", func(table *schema.Blueprint) {
		table.Timestamp("deletion_requested_at").Nullable()
	})
}
