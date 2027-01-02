package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPasswordResetTokensTable(ctx context.Context) error {
	return schema.Create(ctx, "password_reset_tokens", func(table *schema.Blueprint) {
		table.String("email")
		table.String("token")
		table.Timestamp("created_at").Nullable()
		table.Primary("email")
	})
}
