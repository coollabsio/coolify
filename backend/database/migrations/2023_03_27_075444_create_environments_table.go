package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createEnvironmentsTable(ctx context.Context) error {
	return schema.Create(ctx, "environments", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.ForeignID("project_id")
		table.Timestamps()
		table.Unique("name", "project_id")
	})
}
