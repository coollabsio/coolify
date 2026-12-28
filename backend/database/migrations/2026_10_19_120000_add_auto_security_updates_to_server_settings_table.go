package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAutoSecurityUpdatesToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_auto_security_updates_enabled").Default(false)
		table.String("auto_security_updates_time").Default("03:00")
	})
}
