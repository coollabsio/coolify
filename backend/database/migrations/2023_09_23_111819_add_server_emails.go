package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerEmails(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Boolean("unreachable_email_sent").Default(false)
		table.DropColumn("unreachable_count")
	})
}
