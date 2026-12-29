package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerRegistryUrlToInstanceSettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("docker_registry_url").Default("docker.io")
	})
}
