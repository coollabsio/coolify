package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateSubscriptionsStripe(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Boolean("stripe_invoice_paid").Default(false)
		table.String("stripe_subscription_id").Nullable()
		table.String("stripe_customer_id").Nullable()
		table.Boolean("stripe_cancel_at_period_end").Default(false)
		table.String("lemon_subscription_id").Nullable().Change()
		table.String("lemon_order_id").Nullable().Change()
		table.String("lemon_product_id").Nullable().Change()
		table.String("lemon_variant_id").Nullable().Change()
		table.String("lemon_variant_name").Nullable().Change()
		table.String("lemon_customer_id").Nullable().Change()
		table.String("lemon_status").Nullable().Change()
		table.String("lemon_renews_at").Nullable().Change()
		table.String("lemon_update_payment_menthod_url").Nullable().Change()
	})
}
