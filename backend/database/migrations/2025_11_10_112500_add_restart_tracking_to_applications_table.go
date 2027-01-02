package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartTrackingToApplicationsTable(ctx context.Context) error {
	if err := addMissing(ctx, "applications", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "applications", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "applications", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	})
}
