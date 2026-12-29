package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitToApplicationPreviews(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
		table.Integer("max_restart_count").Default(10)
		table.Boolean("restart_limit_reached").Default(false)
		table.Timestamp("last_restart_at").Nullable()
		table.String("last_restart_type").Length(10).Nullable()
	})
}
