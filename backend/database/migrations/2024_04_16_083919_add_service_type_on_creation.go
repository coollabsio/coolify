package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServiceTypeOnCreation(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.String("service_type").Nullable()
	})
}
