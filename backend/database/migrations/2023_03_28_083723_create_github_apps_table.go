package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGithubAppsTable(ctx context.Context) error {
	return schema.Create(ctx, "github_apps", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("organization").Nullable()
		table.String("api_url")
		table.String("html_url")
		table.String("custom_user").Default("git")
		table.Integer("custom_port").Default(22)
		table.Integer("app_id").Nullable()
		table.Integer("installation_id").Nullable()
		table.String("client_id").Nullable()
		table.Text("client_secret").Nullable()
		table.Text("webhook_secret").Nullable()
		table.Boolean("is_system_wide").Default(false)
		table.Boolean("is_public").Default(false)
		table.ForeignID("private_key_id").Nullable()
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
