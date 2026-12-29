package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGpuSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_gpu_enabled").Default(false)
		table.String("gpu_driver").Default("nvidia")
		table.String("gpu_count").Nullable()
		table.String("gpu_device_ids").Nullable()
		table.Text("gpu_options").Nullable()
	})
}
