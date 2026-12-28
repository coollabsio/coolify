package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeSentinelOnByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_sentinel_enabled").Default(true).Change()
	})
}
