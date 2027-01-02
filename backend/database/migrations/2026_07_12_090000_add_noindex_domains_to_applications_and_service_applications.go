package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNoindexDomainsToApplicationsAndServiceApplications(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.JSON("noindex_domains").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.JSON("noindex_domains").Nullable()
	})
}
