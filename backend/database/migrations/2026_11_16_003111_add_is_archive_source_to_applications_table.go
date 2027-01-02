package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsArchiveSourceToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("is_archive_source").Default(false)
	})
}
