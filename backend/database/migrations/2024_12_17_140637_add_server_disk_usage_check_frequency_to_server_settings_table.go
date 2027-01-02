package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerDiskUsageCheckFrequencyToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("server_disk_usage_check_frequency").Default("0 23 * * *")
	})
}
