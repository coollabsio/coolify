package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateWebhooksType(ctx context.Context) error {
	// Change also drops the check of the old enum.
	return schema.Alter(ctx, "webhooks", func(table *schema.Blueprint) {
		table.String("type").Change()
	})
}
