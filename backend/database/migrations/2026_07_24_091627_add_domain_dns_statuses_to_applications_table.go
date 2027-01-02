package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainDnsStatusesToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.JSON("domain_dns_statuses").Nullable()
	})
}
