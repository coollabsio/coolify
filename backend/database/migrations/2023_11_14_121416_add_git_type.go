package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGitType(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.String("git_type").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("git_type").Nullable()
	})
}
