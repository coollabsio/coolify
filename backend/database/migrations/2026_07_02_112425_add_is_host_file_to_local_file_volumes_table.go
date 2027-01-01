package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsHostFileToLocalFileVolumesTable(ctx context.Context) error {
	return addMissing(ctx, "local_file_volumes", "is_host_file", func(table *schema.Blueprint) {
		table.Boolean("is_host_file").Default(false)
	})
}
