package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSubscriptionsTable(ctx context.Context) error {
	return schema.Create(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.ID()
		table.String("lemon_subscription_id")
		table.String("lemon_order_id")
		table.String("lemon_product_id")
		table.String("lemon_variant_id")
		table.String("lemon_variant_name")
		table.String("lemon_customer_id")
		table.String("lemon_status")
		table.String("lemon_trial_ends_at").Nullable()
		table.String("lemon_renews_at")
		table.String("lemon_ends_at").Nullable()
		table.String("lemon_update_payment_menthod_url")
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
