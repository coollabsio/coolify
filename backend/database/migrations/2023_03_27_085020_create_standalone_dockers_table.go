package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStandaloneDockersTable(ctx context.Context) error {
	return schema.Create(ctx, "standalone_dockers", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("uuid").Unique()
		table.String("network")
		table.ForeignID("server_id")
		table.Timestamps()
		table.Unique("server_id", "network")
	})
}
