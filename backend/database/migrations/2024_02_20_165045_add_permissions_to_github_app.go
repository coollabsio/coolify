package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPermissionsToGithubApp(ctx context.Context) error {
	return schema.Alter(ctx, "github_apps", func(table *schema.Blueprint) {
		table.String("contents").Nullable()
		table.String("metadata").Nullable()
		table.String("pull_requests").Nullable()
		table.String("administration").Nullable()
	})
}
