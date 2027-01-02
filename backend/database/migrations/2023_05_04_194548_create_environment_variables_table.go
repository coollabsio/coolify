package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Create(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.ID()
		table.String("key")
		table.String("value").Nullable()
		table.Boolean("is_build_time").Default(false)
		table.Boolean("is_preview").Default(false)
		table.ForeignID("application_id").Nullable()
		table.ForeignID("service_id").Nullable()
		table.ForeignID("database_id").Nullable()
		table.Timestamps()
		table.Unique("key", "application_id", "is_build_time", "is_preview")
		table.Unique("key", "service_id", "is_build_time", "is_preview")
		table.Unique("key", "database_id", "is_build_time", "is_preview")
	})
}
