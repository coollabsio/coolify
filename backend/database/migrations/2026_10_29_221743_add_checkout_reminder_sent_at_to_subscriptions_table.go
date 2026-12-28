package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCheckoutReminderSentAtToSubscriptionsTable(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Timestamp("stripe_checkout_reminder_sent_at").Nullable()
	})
}
