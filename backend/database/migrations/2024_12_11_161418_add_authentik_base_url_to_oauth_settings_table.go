package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAuthentikBaseUrlToOauthSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "oauth_settings", func(table *schema.Blueprint) {
		table.String("base_url").Nullable()
	})
}
