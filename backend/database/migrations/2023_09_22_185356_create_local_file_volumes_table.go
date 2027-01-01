package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createLocalFileVolumesTable(ctx context.Context) error {
	return schema.Create(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid")
		table.Text("fs_path")
		table.String("mount_path")
		table.Text("content").Nullable()
		table.String("resource_type").Nullable()
		table.ForeignID("resource_id").Nullable()
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Unique("mount_path", "resource_id", "resource_type")
	})
}
