package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func makeRestartLimitsOptIn(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(0).Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(0).Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(0).Change()
	}); err != nil {
		return err
	}
	return clearRestartLimits(newRun(ctx))
}

// clearRestartLimits has no transaction, so that it locks only some rows of a large table at a time.
func clearRestartLimits(r *run) error {
	for _, table := range []string{"applications", "application_previews", "service_applications"} {
		for {
			result, err := db.From(r.ctx).ExecContext(r.ctx, fmt.Sprintf(`UPDATE %[1]s SET max_restart_count = 0, restart_limit_reached = false
				WHERE id IN (SELECT id FROM %[1]s WHERE max_restart_count = 10 ORDER BY id LIMIT 5000)`, table))
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil {
				return err
			} else if count == 0 {
				break
			}
		}
	}
	return nil
}
