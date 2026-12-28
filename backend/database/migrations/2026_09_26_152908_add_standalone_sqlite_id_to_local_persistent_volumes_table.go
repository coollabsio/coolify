package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStandaloneSqliteIdToLocalPersistentVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.ForeignID("standalone_sqlite_id").Nullable().Constrained().NullOnDelete()
	})
}
