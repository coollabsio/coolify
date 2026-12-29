package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGiteaWebhookToApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("manual_webhook_secret_gitea").Nullable()
	})
}
