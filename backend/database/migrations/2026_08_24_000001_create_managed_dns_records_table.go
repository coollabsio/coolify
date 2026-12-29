package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createManagedDnsRecordsTable(ctx context.Context) error {
	return schema.Create(ctx, "managed_dns_records", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.ForeignID("integration_token_id").Constrained().CascadeOnDelete()
		table.ForeignID("dns_provider_zone_id").Constrained().CascadeOnDelete()
		table.String("resource_type").Nullable()
		table.ForeignID("resource_id").Nullable()
		table.String("provider_record_id")
		table.String("type").Length(16)
		table.String("name")
		table.String("content")
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Unique("dns_provider_zone_id", "provider_record_id")
		table.Index("team_id", "name")
	})
}
