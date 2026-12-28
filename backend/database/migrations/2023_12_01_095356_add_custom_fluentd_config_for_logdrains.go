package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomFluentdConfigForLogdrains(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_logdrain_custom_enabled").Default(false)
		table.Text("logdrain_custom_config").Nullable()
		table.Text("logdrain_custom_config_parser").Nullable()
	})
}
