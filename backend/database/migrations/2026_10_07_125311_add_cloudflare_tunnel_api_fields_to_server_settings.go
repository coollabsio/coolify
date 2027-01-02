package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCloudflareTunnelApiFieldsToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("cloudflare_tunnel_id").Nullable()
		table.String("cloudflare_tunnel_account_id").Nullable()
		table.ForeignID("cloudflare_tunnel_integration_token_id").Nullable().References("integration_tokens").NullOnDelete()
	})
}
