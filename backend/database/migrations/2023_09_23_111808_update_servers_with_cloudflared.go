package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServersWithCloudflared(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_cloudflare_tunnel").Default(false)
	})
}
