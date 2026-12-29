package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRawComposeDeployment(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_raw_compose_deployment_enabled").Default(false)
	})
}
