package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIgnoresComposeDriverOptionsToLocalPersistentVolumesTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.Boolean("ignores_compose_driver_options").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "local_persistent_volumes" set "ignores_compose_driver_options" = true`)
}
