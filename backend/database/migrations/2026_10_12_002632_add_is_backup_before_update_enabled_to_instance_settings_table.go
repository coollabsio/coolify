package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsBackupBeforeUpdateEnabledToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_backup_before_update_enabled").Default(true)
	})
}
