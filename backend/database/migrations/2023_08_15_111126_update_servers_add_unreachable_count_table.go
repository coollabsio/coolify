package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServersAddUnreachableCountTable(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Integer("unreachable_count").Default(0)
	})
}
