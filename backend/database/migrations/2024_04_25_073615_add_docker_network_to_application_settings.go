package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerNetworkToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("connect_to_docker_network").Default(false)
	})
}
