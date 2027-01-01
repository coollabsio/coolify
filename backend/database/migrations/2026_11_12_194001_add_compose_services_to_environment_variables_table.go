package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addComposeServicesToEnvironmentVariablesTable(ctx context.Context) error {
	return addMissing(ctx, "environment_variables", "compose_services", func(table *schema.Blueprint) {
		table.JSON("compose_services").Nullable()
	})
}
