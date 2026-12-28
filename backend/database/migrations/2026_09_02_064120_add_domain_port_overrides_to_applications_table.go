package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainPortOverridesToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.JSON("domain_port_overrides").Nullable()
	})
}
