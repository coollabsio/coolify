package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsForceHttpsEnabledToServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_force_https_enabled").Default(true)
	})
}
