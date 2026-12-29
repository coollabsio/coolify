package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDescriptionToEnvironments(ctx context.Context) error {
	return schema.Alter(ctx, "environments", func(table *schema.Blueprint) {
		table.String("description").Nullable()
	})
}
