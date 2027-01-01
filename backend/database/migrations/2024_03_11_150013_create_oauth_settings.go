package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createOauthSettings(ctx context.Context) error {
	return schema.Create(ctx, "oauth_settings", func(table *schema.Blueprint) {
		table.ID()
		table.String("provider").Unique()
		table.Boolean("enabled").Default(false)
		table.String("client_id").Nullable()
		table.Text("client_secret").Nullable()
		table.String("redirect_uri").Nullable()
		table.String("tenant").Nullable()
		table.Timestamps()
	})
}
