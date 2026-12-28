package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDiskUsagePercentageToServers(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("cleanup_after_percentage").Default(80)
	})
}
