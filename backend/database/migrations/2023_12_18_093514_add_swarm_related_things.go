package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSwarmRelatedThings(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Integer("swarm_replicas").Default(1)
		table.Text("swarm_placement_constraints").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_swarm_only_worker_nodes").Default(true)
	})
}
