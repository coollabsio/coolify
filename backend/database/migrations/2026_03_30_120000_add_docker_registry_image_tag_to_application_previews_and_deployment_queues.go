package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerRegistryImageTagToApplicationPreviewsAndDeploymentQueues(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.String("docker_registry_image_tag").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("docker_registry_image_tag").Nullable()
	})
}
