package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPendingInitializationToLocalFileVolumesTable(ctx context.Context) error {
	return schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.Boolean("pending_initialization").Default(false)
	})
}
