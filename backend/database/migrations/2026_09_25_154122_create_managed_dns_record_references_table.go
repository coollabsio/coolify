package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createManagedDnsRecordReferencesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "managed_dns_record_references", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("managed_dns_record_id").Constrained().CascadeOnDelete()
		table.String("resource_type")
		table.ForeignID("resource_id")
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Unique("managed_dns_record_id", "resource_type", "resource_id").Name("managed_dns_record_references_unique")
	}); err != nil {
		return err
	}
	if err := exec(ctx, `
insert into "managed_dns_record_references" ("managed_dns_record_id", "resource_type", "resource_id", "created_at", "updated_at")
    select "id", "resource_type", "resource_id", date_trunc('second', now()), date_trunc('second', now()) from "managed_dns_records"
    where "resource_type" is not null and "resource_id" is not null order by "id"
`); err != nil {
		return err
	}
	if err := exec(ctx, `drop index "managed_dns_records_resource_type_resource_id_index"`); err != nil {
		return err
	}
	return schema.Alter(ctx, "managed_dns_records", func(table *schema.Blueprint) {
		table.DropColumn("resource_type", "resource_id")
	})
}
