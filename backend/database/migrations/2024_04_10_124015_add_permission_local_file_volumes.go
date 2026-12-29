package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPermissionLocalFileVolumes(ctx context.Context) error {
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.String("chown").Nullable()
		table.String("chmod").Nullable()
	})
}
