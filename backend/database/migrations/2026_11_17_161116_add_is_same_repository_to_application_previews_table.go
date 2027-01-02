package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsSameRepositoryToApplicationPreviewsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Boolean("is_same_repository").Default(false)
	})
}
