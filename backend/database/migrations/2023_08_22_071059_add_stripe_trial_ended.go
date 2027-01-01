package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStripeTrialEnded(ctx context.Context) error {
	return schema.Alter(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.Boolean("stripe_trial_already_ended").Default(false)
	})
}
