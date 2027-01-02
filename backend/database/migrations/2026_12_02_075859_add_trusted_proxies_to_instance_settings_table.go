package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTrustedProxiesToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Text("trusted_proxies").Nullable()
	})
}
