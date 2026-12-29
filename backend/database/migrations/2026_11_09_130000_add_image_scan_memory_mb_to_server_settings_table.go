package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addImageScanMemoryMbToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("image_scan_memory_mb").Default(1024)
	})
}
