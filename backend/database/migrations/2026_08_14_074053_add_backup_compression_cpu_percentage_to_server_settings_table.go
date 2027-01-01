package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBackupCompressionCpuPercentageToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.SmallInteger("backup_compression_cpu_percentage").Default(25)
	})
}
