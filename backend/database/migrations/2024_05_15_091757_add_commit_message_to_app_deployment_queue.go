package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCommitMessageToAppDeploymentQueue(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("commit_message").Length(50).Nullable()
	})
}
