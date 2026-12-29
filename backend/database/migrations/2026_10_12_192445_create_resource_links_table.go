package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createResourceLinksTable(ctx context.Context) error {
	return schema.Create(ctx, "resource_links", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("environment_id").Constrained().CascadeOnDelete()
		table.String("source_type")
		table.ForeignID("source_id")
		table.String("target_type")
		table.ForeignID("target_id")
		table.String("label").Length(64).Nullable()
		table.BigInteger("created_by").Nullable().References("users").NullOnDelete()
		table.Timestamps()
		table.Index("source_type", "source_id")
		table.Index("target_type", "target_id")
		table.Unique("environment_id", "source_type", "source_id", "target_type", "target_id").Name("resource_links_unique_direction")
	})
}
