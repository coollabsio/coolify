package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.ForeignID("service_id").Nullable()
	})
}
