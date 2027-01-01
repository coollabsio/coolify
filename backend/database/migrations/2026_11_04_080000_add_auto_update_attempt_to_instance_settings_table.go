package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAutoUpdateAttemptToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("auto_update_target_version").Nullable()
		table.Timestamp("auto_update_started_at").Nullable()
	})
}
