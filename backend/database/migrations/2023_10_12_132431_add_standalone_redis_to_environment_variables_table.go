package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStandaloneRedisToEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.ForeignID("standalone_redis_id").Nullable()
	})
}
