package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addComposeStatusToLocalFileVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.String("compose_status").Length(16).Nullable()
	})
}
