package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsBuildtimeOnlyToEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_buildtime_only").Default(false)
	})
}
