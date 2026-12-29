package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDescriptionFieldToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("description").Nullable()
	})
}
