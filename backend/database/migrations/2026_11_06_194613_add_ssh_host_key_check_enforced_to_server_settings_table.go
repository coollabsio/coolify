package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSshHostKeyCheckEnforcedToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_ssh_host_key_check_enforced").Default(false)
	})
}
