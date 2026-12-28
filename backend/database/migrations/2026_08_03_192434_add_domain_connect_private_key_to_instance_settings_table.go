package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainConnectPrivateKeyToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Text("domain_connect_private_key").Nullable()
	})
}
