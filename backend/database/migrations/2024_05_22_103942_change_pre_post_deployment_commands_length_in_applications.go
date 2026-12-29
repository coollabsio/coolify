package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changePrePostDeploymentCommandsLengthInApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("post_deployment_command").Nullable().Change()
		table.Text("pre_deployment_command").Nullable().Change()
	})
}
