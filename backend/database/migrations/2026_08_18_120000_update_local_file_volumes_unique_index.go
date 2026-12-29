package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateLocalFileVolumesUniqueIndex(ctx context.Context) error {
	if err := schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.String("fs_path_hash").Length(64).Nullable()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "local_file_volumes" set "fs_path_hash" = encode(sha256(convert_to(coalesce("fs_path", ''), 'UTF8')), 'hex')`); err != nil {
		return err
	}
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.String("fs_path_hash").Length(64).Change()
		table.DropUnique("local_file_volumes_mount_path_resource_id_resource_type_unique")
		table.Unique("fs_path_hash", "mount_path", "resource_id", "resource_type").Name("local_file_volumes_source_mount_resource_unique")
	})
}
