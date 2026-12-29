package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeForeignIdEnvironmentVariables(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.DropColumn("service_id", "database_id")
		table.ForeignID("standalone_postgresql_id").Nullable()
	})
}
