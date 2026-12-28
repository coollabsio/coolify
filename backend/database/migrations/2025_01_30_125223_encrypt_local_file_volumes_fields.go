package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func encryptLocalFileVolumesFields(ctx context.Context) error {
	if err := schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.Text("mount_path").Nullable().Change()
	}); err != nil {
		return err
	}
	r := newRun(ctx)
	return r.encryptPlain("local_file_volumes", "fs_path", "mount_path", "content")
}
