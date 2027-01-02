package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainEndpointsToServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.JSON("domain_endpoints").Nullable()
	})
}
