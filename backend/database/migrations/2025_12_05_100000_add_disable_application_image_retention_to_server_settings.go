package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDisableApplicationImageRetentionToServerSettings(ctx context.Context) error {
	return addMissing(ctx, "server_settings", "disable_application_image_retention", func(table *schema.Blueprint) {
		table.Boolean("disable_application_image_retention").Default(false)
	})
}
