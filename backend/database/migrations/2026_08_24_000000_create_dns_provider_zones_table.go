package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createDnsProviderZonesTable(ctx context.Context) error {
	return schema.Create(ctx, "dns_provider_zones", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("integration_token_id").Constrained().CascadeOnDelete()
		table.String("provider_zone_id")
		table.String("name").Index()
		table.String("account_id").Nullable()
		table.String("account_name").Nullable()
		table.Timestamps()
		table.Unique("integration_token_id", "provider_zone_id")
	})
}
