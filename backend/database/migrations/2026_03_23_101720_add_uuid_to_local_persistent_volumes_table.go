package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUuidToLocalPersistentVolumesTable(ctx context.Context) error {
	if err := addMissing(ctx, "local_persistent_volumes", "uuid", func(table *schema.Blueprint) {
		table.String("uuid").Nullable()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "local_persistent_volumes" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24) where "uuid" is null`); err != nil {
		return err
	}
	return schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.String("uuid").Change()
		table.Unique("uuid")
	})
}
