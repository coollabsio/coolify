package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addApplicationIdToServiceDatabasesTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.ForeignID("service_id").Nullable().Change()
		table.ForeignID("application_id").Nullable().Index()
	})
}
