package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRollingUpdateDrainSecondsToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Integer("rolling_update_drain_seconds").Default(5).Comment("Seconds to wait after the new container is healthy before old containers stop during a rolling update (0-300). 0 turns the wait off.")
	})
}
