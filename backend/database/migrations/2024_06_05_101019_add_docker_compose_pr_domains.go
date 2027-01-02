package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerComposePrDomains(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Text("docker_compose_domains").Nullable()
	})
}
