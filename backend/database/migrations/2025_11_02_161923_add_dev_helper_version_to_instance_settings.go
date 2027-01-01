package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDevHelperVersionToInstanceSettings(ctx context.Context) error {
	return addMissing(ctx, "instance_settings", "dev_helper_version", func(table *schema.Blueprint) {
		table.String("dev_helper_version").Nullable()
	})
}
