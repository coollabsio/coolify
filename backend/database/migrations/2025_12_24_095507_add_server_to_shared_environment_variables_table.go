package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerToSharedEnvironmentVariablesTable(ctx context.Context) error {
	if err := exec(ctx, `ALTER TABLE shared_environment_variables DROP CONSTRAINT IF EXISTS shared_environment_variables_type_check`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE shared_environment_variables ADD CONSTRAINT shared_environment_variables_type_check CHECK (type IN ('team', 'project', 'environment', 'server'))`); err != nil {
		return err
	}
	return schema.Alter(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.ForeignID("server_id").Nullable().Constrained().CascadeOnDelete()
		table.Unique("key", "server_id", "team_id")
	})
}
