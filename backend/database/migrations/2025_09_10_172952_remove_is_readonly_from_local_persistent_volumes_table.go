package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeIsReadonlyFromLocalPersistentVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.DropColumn("is_readonly")
	})
}
