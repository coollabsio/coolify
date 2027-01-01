package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addManualWebhookSecret(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("manual_webhook_secret_github").Nullable()
		table.String("manual_webhook_secret_gitlab").Nullable()
	})
}
