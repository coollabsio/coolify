package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServicesTable(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.ForeignID("server_id").Nullable()
		table.Text("description").Nullable()
		table.Text("docker_compose_raw")
		table.Text("docker_compose").Nullable()
	})
}
