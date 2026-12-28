package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGitHttpsCredentialsToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("git_https_username").Nullable()
		table.Text("git_https_password").Nullable()
	})
}
