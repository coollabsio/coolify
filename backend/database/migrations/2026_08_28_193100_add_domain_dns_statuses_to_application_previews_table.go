package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainDnsStatusesToApplicationPreviewsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.JSON("domain_dns_statuses").Nullable()
	})
}
