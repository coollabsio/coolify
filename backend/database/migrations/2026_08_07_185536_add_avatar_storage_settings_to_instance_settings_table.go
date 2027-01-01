package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAvatarStorageSettingsToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("avatar_storage_type").Default("local")
		table.ForeignID("avatar_s3_storage_id").Nullable().References("s3_storages").NullOnDelete()
	})
}
