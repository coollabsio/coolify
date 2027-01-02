package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBatchUuidColumnToActivityLogTable(ctx context.Context) error {
	return schema.Alter(ctx, "activity_log", func(table *schema.Blueprint) {
		table.UUID("batch_uuid").Nullable()
	})
}
