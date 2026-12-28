package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPrDeploymentsPublicEnabledToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_pr_deployments_public_enabled").Default(false)
	})
}
