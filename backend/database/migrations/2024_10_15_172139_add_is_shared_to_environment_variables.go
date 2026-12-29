package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsSharedToEnvironmentVariables(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_shared").Default(false)
	})
}
