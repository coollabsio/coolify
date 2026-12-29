package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStopGracePeriodToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Integer("stop_grace_period").Nullable().Comment("Seconds to wait for graceful shutdown before forcing container stop (1-3600). Null uses default of 30 seconds.")
	})
}
