package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGiteaAppsTable(ctx context.Context) error {
	return schema.Create(ctx, "gitea_apps", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("organization").Nullable()
		table.String("api_url")
		table.String("html_url")
		table.Integer("custom_port").Default(22)
		table.String("custom_user").Default("git")
		table.Boolean("is_system_wide").Default(false)
		table.Boolean("is_public").Default(false)
		table.Text("client_id").Nullable()
		table.Text("client_secret").Nullable()
		table.Text("access_token").Nullable()
		table.Text("refresh_token").Nullable()
		table.Integer("expires_at").Nullable()
		table.String("redirect_uri").Nullable()
		table.Text("webhook_secret").Nullable()
		table.ForeignID("private_key_id").Nullable()
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
