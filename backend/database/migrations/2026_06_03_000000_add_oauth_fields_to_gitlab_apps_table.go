package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOauthFieldsToGitlabAppsTable(ctx context.Context) error {
	return schema.Alter(ctx, "gitlab_apps", func(table *schema.Blueprint) {
		table.Text("client_id").Nullable()
		table.Text("client_secret").Nullable()
		table.Text("access_token").Nullable()
		table.Text("refresh_token").Nullable()
		table.Integer("expires_at").Nullable()
		table.String("redirect_uri").Nullable()
	})
}
