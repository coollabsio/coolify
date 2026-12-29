package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func disableApiByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_api_enabled").Default(false).Change()
	})
}
