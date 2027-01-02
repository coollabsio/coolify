package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSponsorshipDisable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("is_notification_sponsorship_enabled").Default(true)
	})
}
