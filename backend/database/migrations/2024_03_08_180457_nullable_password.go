package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func nullablePassword(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.String("password").Nullable().Change()
	})
}
