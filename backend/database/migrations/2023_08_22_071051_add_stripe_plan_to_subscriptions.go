package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStripePlanToSubscriptions(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.String("stripe_plan_id").Nullable()
	})
}
