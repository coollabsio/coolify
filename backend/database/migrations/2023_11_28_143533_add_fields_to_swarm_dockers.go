package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addFieldsToSwarmDockers(ctx context.Context) error {
	return schema.Alter(ctx, "swarm_dockers", func(table *schema.Blueprint) {
		table.String("network")
		table.Unique("server_id", "network")
	})
}
