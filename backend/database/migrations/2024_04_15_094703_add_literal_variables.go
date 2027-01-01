package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLiteralVariables(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_literal").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_literal").Default(false)
	})
}
