package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addVariableFsPathToLocalFileVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.Text("variable_fs_path").Nullable()
	})
}
