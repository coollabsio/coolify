package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAutoCancelSupersededDeployments(ctx context.Context) error {
	if err := addMissing(ctx, "application_settings", "is_auto_cancel_queued_deployments_enabled", func(table *schema.Blueprint) {
		table.Boolean("is_auto_cancel_queued_deployments_enabled").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "application_settings", "is_auto_cancel_building_deployments_enabled", func(table *schema.Blueprint) {
		table.Boolean("is_auto_cancel_building_deployments_enabled").Default(false)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "application_deployment_queues", "deploy_started_at", func(table *schema.Blueprint) {
		table.Timestamp("deploy_started_at").Nullable()
	})
}
