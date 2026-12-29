package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerNetworkToServices(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.Boolean("connect_to_docker_network").Default(false)
	})
}
