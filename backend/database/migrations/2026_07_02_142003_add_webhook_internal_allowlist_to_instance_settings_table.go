package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addWebhookInternalAllowlistToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.JSON("webhook_allowed_internal_hosts").Nullable()
		table.Boolean("webhook_allow_localhost").Default(false)
	})
}
