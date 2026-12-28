package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addImageScannerTimeAndCpuLimitsToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("image_scan_syft_timeout").Default(600)
		table.Integer("image_scan_grype_timeout").Default(600)
		table.Decimal("image_scan_cpus", 5, 2).Default("1")
	})
}
