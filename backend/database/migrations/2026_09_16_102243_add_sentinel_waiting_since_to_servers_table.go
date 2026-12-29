package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSentinelWaitingSinceToServersTable(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Timestamp("sentinel_waiting_since").Nullable()
	})
}
