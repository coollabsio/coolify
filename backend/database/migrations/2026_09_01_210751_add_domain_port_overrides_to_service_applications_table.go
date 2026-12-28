package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainPortOverridesToServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.JSON("domain_port_overrides").Nullable()
	})
}
