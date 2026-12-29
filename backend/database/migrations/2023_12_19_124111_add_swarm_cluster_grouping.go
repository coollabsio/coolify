package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSwarmClusterGrouping(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Integer("swarm_cluster").Nullable()
	})
}
