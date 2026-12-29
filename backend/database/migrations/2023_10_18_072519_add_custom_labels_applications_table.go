package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomLabelsApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("custom_labels").Nullable()
	})
}
