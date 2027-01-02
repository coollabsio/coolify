package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createGithubRunnerConfigsTable(ctx context.Context) error {
	return schema.Create(ctx, "github_runner_configs", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.ForeignID("github_app_id").Constrained().CascadeOnDelete()
		table.JSON("labels")
		table.Boolean("is_enabled").Default(true)
		table.Boolean("is_dedicated").Default(false)
		table.SmallInteger("max_runners").Default(2)
		table.String("docker_mode").Default("none")
		table.String("runner_image").Nullable()
		table.String("cpu_limit").Nullable()
		table.String("memory_limit").Nullable()
		table.Integer("capacity_wait_timeout").Default(60)
		table.Integer("idle_timeout").Default(10)
		table.Integer("job_timeout").Default(360)
		table.Timestamps()
		table.Unique("server_id")
	})
}
