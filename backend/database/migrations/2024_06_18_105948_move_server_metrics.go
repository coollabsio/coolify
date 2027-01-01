package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func moveServerMetrics(ctx context.Context) error {
	if err := schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.DropColumn("is_metrics_enabled")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_metrics_enabled").Default(false)
		table.Integer("metrics_refresh_rate_seconds").Default(5)
		table.Integer("metrics_history_days").Default(30)
		table.String("metrics_token").Nullable()
	})
}
