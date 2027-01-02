package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLogArchiveLimitsToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("log_archive_max_file_mb").Default(10)
		table.Integer("log_archive_max_total_mb").Default(1024)
		table.Integer("log_archive_retention_days").Default(7)
	})
}
