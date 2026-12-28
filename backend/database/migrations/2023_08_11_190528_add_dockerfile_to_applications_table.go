package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerfileToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("dockerfile").Nullable()
	})
}
