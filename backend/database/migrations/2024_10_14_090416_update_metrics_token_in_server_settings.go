package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateMetricsTokenInServerSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.DropColumn("metrics_token", "metrics_refresh_rate_seconds", "metrics_history_days", "is_server_api_enabled")
		table.Boolean("is_sentinel_enabled").Default(false)
		table.Text("sentinel_token").Nullable()
		table.Integer("sentinel_metrics_refresh_rate_seconds").Default(10)
		table.Integer("sentinel_metrics_history_days").Default(7)
		table.Integer("sentinel_push_interval_seconds").Default(60)
		table.String("sentinel_custom_url").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Timestamp("sentinel_updated_at").Default(now())
	})
}
