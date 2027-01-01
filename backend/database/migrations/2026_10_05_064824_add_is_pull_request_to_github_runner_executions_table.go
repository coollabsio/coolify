package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsPullRequestToGithubRunnerExecutionsTable(ctx context.Context) error {
	return schema.Alter(ctx, "github_runner_executions", func(table *schema.Blueprint) {
		table.Boolean("is_pull_request").Default(false)
	})
}
