package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStripePastDue(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Boolean("stripe_past_due").Default(false)
	})
}
