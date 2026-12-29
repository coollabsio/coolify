package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitToStandalonePostgresqls(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(10)
		table.Boolean("restart_limit_reached").Default(false)
	})
}
