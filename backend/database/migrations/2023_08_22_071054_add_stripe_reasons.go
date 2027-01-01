package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStripeReasons(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.String("stripe_feedback").Nullable()
		table.String("stripe_comment").Nullable()
	})
}
