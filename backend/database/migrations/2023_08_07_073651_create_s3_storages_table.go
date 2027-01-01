package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createS3StoragesTable(ctx context.Context) error {
	return schema.Create(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.Text("description").Nullable()
		table.String("region").Default("us-east-1")
		table.Text("key")
		table.Text("secret")
		table.Text("bucket")
		table.Text("endpoint").Nullable()
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
