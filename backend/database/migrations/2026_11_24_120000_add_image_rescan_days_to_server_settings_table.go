package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addImageRescanDaysToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.SmallInteger("image_rescan_days").Default(1)
	})
}
