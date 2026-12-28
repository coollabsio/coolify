package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addEndedAtToSubscriptionsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Timestamp("ended_at").Nullable().Index()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "subscriptions" set "ended_at" = updated_at where "stripe_invoice_paid" = false and "stripe_past_due" = false`)
}
