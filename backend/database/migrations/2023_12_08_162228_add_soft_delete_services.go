package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSoftDeleteServices(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.SoftDeletes()
	})
}
