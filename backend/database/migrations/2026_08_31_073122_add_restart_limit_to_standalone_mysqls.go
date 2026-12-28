package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitToStandaloneMysqls(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Integer("max_restart_count").Default(10)
		table.Boolean("restart_limit_reached").Default(false)
	})
}
