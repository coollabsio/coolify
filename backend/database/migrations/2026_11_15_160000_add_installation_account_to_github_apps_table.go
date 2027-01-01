package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addInstallationAccountToGithubAppsTable(ctx context.Context) error {
	return schema.Alter(ctx, "github_apps", func(table *schema.Blueprint) {
		table.String("installation_account").Nullable()
	})
}
