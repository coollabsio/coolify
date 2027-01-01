package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeSwarmProperties(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.RenameColumn("is_part_of_swarm", "is_swarm_manager")
		table.Boolean("is_swarm_worker").Default(false)
	})
}
