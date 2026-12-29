package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addWebhookAuthorizationHeaderToWebhookNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "webhook_notification_settings", func(table *schema.Blueprint) {
		table.Text("webhook_authorization_header").Nullable()
	})
}
