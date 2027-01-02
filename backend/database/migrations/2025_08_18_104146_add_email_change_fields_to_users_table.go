package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addEmailChangeFieldsToUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.String("pending_email").Nullable()
		table.String("email_change_code").Length(6).Nullable()
		table.Timestamp("email_change_code_expires_at").Nullable()
	})
}
