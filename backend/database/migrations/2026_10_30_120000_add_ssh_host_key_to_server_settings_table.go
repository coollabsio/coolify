package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSshHostKeyToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Text("ssh_host_key").Nullable()
		table.String("ssh_host_key_source").Nullable()
		table.Timestamp("ssh_host_key_trusted_at").Nullable()
		table.Text("ssh_host_key_pending").Nullable()
		table.Boolean("is_ssh_host_key_check_disabled").Default(false)
	})
}
