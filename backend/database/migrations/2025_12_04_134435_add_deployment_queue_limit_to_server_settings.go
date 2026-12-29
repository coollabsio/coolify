package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDeploymentQueueLimitToServerSettings(ctx context.Context) error {
	return addMissing(ctx, "server_settings", "deployment_queue_limit", func(table *schema.Blueprint) {
		table.Integer("deployment_queue_limit").Default(25)
	})
}
