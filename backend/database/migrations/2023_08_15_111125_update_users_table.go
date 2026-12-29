package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("force_password_reset").Default(false)
	})
}
