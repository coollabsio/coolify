package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsShownOnceToEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_shown_once").Default(false)
	})
}
