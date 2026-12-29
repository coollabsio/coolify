package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTrafficAnalyticsToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_traffic_analytics_enabled").Default(false)
		table.Text("geoip_maxmind_license_key").Nullable()
		table.Integer("traffic_topn").Default(50)
		table.Integer("traffic_sample_threshold").Default(0)
		table.Integer("traffic_retention_1h_days").Default(30)
		table.Integer("traffic_retention_1d_days").Default(395)
		table.Boolean("is_geoip_enabled").Default(true)
		table.Integer("geoip_refresh_days").Default(30)
	})
}
