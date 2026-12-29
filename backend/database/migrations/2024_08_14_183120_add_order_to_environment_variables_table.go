package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOrderToEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Integer("order").Nullable()
	})
}
