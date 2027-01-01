package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeEnvVarValueLength(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Text("value").Nullable().Change()
	})
}
