package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAllowPullRequestsToGithubRunnerConfigsTable(ctx context.Context) error {
	return schema.Alter(ctx, "github_runner_configs", func(table *schema.Blueprint) {
		table.Boolean("allow_pull_requests").Default(false)
	})
}
