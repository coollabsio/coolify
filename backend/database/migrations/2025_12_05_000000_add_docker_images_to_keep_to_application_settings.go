package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerImagesToKeepToApplicationSettings(ctx context.Context) error {
	return addMissing(ctx, "application_settings", "docker_images_to_keep", func(table *schema.Blueprint) {
		table.Integer("docker_images_to_keep").Default(2)
	})
}
