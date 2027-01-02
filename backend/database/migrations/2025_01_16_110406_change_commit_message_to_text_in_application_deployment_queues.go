package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeCommitMessageToTextInApplicationDeploymentQueues(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Text("commit_message").Nullable().Change()
	})
}
