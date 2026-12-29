package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTypeToS3StoragesTable(ctx context.Context) error {
	return schema.Alter(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.String("type").Default("s3")
		table.Text("bucket").Nullable().Change()
		table.ForeignID("private_key_id").Nullable().Constrained().NullOnDelete()
	})
}
