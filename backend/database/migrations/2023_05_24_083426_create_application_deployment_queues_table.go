package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createApplicationDeploymentQueuesTable(ctx context.Context) error {
	return schema.Create(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.ID()
		table.String("application_id")
		table.String("deployment_uuid").Unique()
		table.Integer("pull_request_id").Default(0)
		table.Boolean("force_rebuild").Default(false)
		table.String("commit").Default("HEAD")
		table.String("status").Default("queued")
		table.Boolean("is_webhook").Default(false)
		table.Timestamps()
	})
}
