package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedToApplicationsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "applications" set "restart_limit_reached" = true where "status"::text like 'exited%' and "restart_count" > 0 and "max_restart_count" > 0 and "restart_count" >= "max_restart_count" and "last_restart_type" = 'crash'`)
}
