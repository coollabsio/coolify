package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeEnvVariableLength(ctx context.Context) error {
	return schema.Alter(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.Text("value").Change()
	})
}
