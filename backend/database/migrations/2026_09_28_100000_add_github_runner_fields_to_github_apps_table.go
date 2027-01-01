package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGithubRunnerFieldsToGithubAppsTable(ctx context.Context) error {
	return schema.Alter(ctx, "github_apps", func(table *schema.Blueprint) {
		table.String("organization_self_hosted_runners").Nullable()
		table.String("actions").Nullable()
		table.JSON("webhook_events").Nullable()
		table.ForeignID("runner_group_id").Nullable()
	})
}
