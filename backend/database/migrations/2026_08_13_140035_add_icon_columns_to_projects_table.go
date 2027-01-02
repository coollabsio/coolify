package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIconColumnsToProjectsTable(ctx context.Context) error {
	return schema.Alter(ctx, "projects", func(table *schema.Blueprint) {
		table.String("icon_path").Nullable()
		table.String("icon_storage_type").Nullable()
		table.ForeignID("icon_s3_storage_id").Nullable().References("s3_storages").NullOnDelete()
	})
}
