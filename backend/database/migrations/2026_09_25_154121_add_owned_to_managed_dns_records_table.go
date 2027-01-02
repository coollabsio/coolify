package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOwnedToManagedDnsRecordsTable(ctx context.Context) error {
	return schema.Alter(ctx, "managed_dns_records", func(table *schema.Blueprint) {
		table.Boolean("owned").Default(false)
	})
}
