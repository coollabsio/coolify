package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addImageCdnUrlToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("image_cdn_url").Nullable()
	})
}
