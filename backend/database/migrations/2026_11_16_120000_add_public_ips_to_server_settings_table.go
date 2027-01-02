package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPublicIpsToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("public_ipv4").Nullable()
		table.String("public_ipv6").Nullable()
	})
}
