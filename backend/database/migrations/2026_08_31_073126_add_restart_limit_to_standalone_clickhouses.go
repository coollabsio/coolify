package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitToStandaloneClickhouses(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(10)
		table.Boolean("restart_limit_reached").Default(false)
	})
}
