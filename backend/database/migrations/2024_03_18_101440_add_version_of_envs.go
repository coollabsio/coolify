package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addVersionOfEnvs(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.String("version").Default("4.0.0-beta.239")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.String("version").Default("4.0.0-beta.239")
	})
}
