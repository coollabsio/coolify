package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func makePortsExposesNullableInApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("ports_exposes").Nullable().Change()
	})
}
