package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsContainerLogArchiveEnabledToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_container_log_archive_enabled").Default(true)
	})
}
