package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func stripeCommentNullable(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Text("stripe_comment").Nullable().Change()
	})
}
