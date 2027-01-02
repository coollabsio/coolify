package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainDnsStatusesToServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.JSON("domain_dns_statuses").Nullable()
	})
}
