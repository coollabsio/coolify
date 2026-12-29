package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCommentToEnvironmentVariablesTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.String("comment").Length(256).Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.String("comment").Length(256).Nullable()
	})
}
