package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStripeRefundedAtToSubscriptionsTable(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Timestamp("stripe_refunded_at").Nullable()
	})
}
