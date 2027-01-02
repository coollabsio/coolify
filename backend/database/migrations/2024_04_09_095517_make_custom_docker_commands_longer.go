package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func makeCustomDockerCommandsLonger(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("custom_docker_run_options").Nullable().Change()
	})
}
