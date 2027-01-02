package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerfileLocationApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("dockerfile_location").Nullable()
	})
}
