package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSwarmDockersTable(ctx context.Context) error {
	return schema.Create(ctx, "swarm_dockers", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("uuid").Unique()
		table.ForeignID("server_id")
		table.Timestamps()
	})
}
