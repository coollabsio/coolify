package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createInstanceSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.ID()
		table.String("public_ipv4").Nullable()
		table.String("public_ipv6").Nullable()
		table.String("fqdn").Nullable()
		table.String("wildcard_domain").Nullable()
		table.String("default_redirect_404").Nullable()
		table.Integer("public_port_min").Default(9000)
		table.Integer("public_port_max").Default(9100)
		table.Boolean("do_not_track").Default(false)
		table.Boolean("is_auto_update_enabled").Default(true)
		table.Boolean("is_registration_enabled").Default(true)
		table.JSON("smtp").Nullable()
		table.Timestamps()
	})
}
