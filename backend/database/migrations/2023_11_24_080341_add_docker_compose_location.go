package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerComposeLocation(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("docker_compose_location").Nullable().Default("/docker-compose.yaml")
		table.String("docker_compose_pr_location").Nullable().Default("/docker-compose.yaml")
		table.Text("docker_compose").Nullable()
		table.Text("docker_compose_pr").Nullable()
		table.Text("docker_compose_raw").Nullable()
		table.Text("docker_compose_pr_raw").Nullable()
		table.Text("docker_compose_domains").Nullable()
	})
}
