package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLogDrains(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_logdrain_newrelic_enabled").Default(false)
		table.String("logdrain_newrelic_license_key").Nullable()
		table.String("logdrain_newrelic_base_uri").Nullable()
		table.Boolean("is_logdrain_highlight_enabled").Default(false)
		table.String("logdrain_highlight_project_id").Nullable()
		table.Boolean("is_logdrain_axiom_enabled").Default(false)
		table.String("logdrain_axiom_dataset_name").Nullable()
		table.String("logdrain_axiom_api_key").Nullable()
	})
}
