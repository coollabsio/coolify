package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateLocalFileVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.Boolean("is_directory").Default(false)
	})
}
