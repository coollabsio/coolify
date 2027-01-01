package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCloneTokenToGitlabAppsTable(ctx context.Context) error {
	return schema.Alter(ctx, "gitlab_apps", func(table *schema.Blueprint) {
		table.Text("clone_access_token").Nullable()
		table.Text("clone_refresh_token").Nullable()
		table.Integer("clone_expires_at").Nullable()
	})
}
