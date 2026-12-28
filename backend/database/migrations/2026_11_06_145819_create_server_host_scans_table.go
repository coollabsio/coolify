package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServerHostScansTable(ctx context.Context) error {
	return schema.Create(ctx, "server_host_scans", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.String("error_code").Nullable()
		table.JSONB("error_context").Nullable()
		table.JSONB("eol").Nullable()
		table.JSONB("summary").Nullable()
		table.JSONB("findings").Nullable()
		table.Boolean("findings_truncated").Default(false)
		table.Timestamp("grype_db_built_at").Nullable()
		table.Timestamp("scanned_at").Nullable()
		table.Timestamps()
		table.Unique("server_id")
	})
}
