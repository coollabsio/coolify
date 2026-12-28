package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addMaxRestartCountToApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(10)
	})
}
