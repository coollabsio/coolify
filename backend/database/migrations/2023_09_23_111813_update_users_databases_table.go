package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateUsersDatabasesTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("marketing_emails").Default(true)
	})
}
