package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRuntimeAndBuildtimeToEnvironmentVariablesTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_runtime").Default(true)
		table.Boolean("is_buildtime").Default(true)
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "is_runtime" = false, "is_buildtime" = true where "is_buildtime_only" = true`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "is_runtime" = true, "is_buildtime" = true where "is_buildtime_only" = false`); err != nil {
		return err
	}
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.DropColumn("is_buildtime_only")
	})
}
