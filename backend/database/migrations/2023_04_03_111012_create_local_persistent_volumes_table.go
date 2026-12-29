package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createLocalPersistentVolumesTable(ctx context.Context) error {
	return schema.Create(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("mount_path")
		table.String("host_path").Nullable()
		table.String("container_id").Nullable()
		table.String("resource_type").Nullable()
		table.ForeignID("resource_id").Nullable()
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Unique("name", "resource_id", "resource_type")
	})
}
