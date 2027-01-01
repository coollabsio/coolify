package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func alterInstanceSettingsAddInstanceName(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("instance_name").Nullable()
	})
}
