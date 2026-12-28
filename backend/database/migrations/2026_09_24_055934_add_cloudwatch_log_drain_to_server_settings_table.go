package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCloudwatchLogDrainToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_logdrain_cloudwatch_enabled").Default(false)
		table.String("logdrain_cloudwatch_region").Nullable()
		table.String("logdrain_cloudwatch_group").Length(512).Nullable()
		table.String("logdrain_cloudwatch_stream_prefix").Nullable()
	})
}
