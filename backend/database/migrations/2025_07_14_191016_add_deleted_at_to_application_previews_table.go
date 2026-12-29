package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDeletedAtToApplicationPreviewsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.SoftDeletes()
	})
}
