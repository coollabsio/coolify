package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOnlyThisServerDeployment(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.Boolean("only_this_server").Default(false)
	})
}
