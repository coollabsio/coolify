package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGithubDeploymentsColumns(ctx context.Context) error {
	if err := schema.Alter(ctx, "github_apps", func(table *schema.Blueprint) {
		table.String("deployments").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.ForeignID("github_deployment_id").Nullable()
		table.String("github_deployment_state").Nullable()
	})
}
