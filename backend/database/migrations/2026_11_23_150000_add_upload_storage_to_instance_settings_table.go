package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUploadStorageToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.ForeignID("upload_s3_storage_id").Nullable().References("s3_storages").NullOnDelete()
	})
}
