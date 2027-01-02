package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGitlabAppsTable(ctx context.Context) error {
	return schema.Create(ctx, "gitlab_apps", func(table *schema.Blueprint) {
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
		table.Integer("app_id").Nullable()
		table.String("app_secret").Nullable()
		table.Integer("oauth_id").Nullable()
		table.String("group_name").Nullable()
		table.Text("public_key").Nullable()
		table.Text("webhook_token").Nullable()
		table.Integer("deploy_key_id").Nullable()
		table.ForeignID("private_key_id").Nullable()
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
