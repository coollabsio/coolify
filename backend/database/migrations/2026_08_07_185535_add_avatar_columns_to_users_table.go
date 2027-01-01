package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAvatarColumnsToUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.String("avatar_path").Nullable()
		table.String("avatar_storage_type").Nullable()
		table.ForeignID("avatar_s3_storage_id").Nullable().References("s3_storages").NullOnDelete()
	})
}
