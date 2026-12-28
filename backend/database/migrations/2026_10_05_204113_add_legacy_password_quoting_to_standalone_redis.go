package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLegacyPasswordQuotingToStandaloneRedis(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("legacy_password_quoting").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "standalone_redis" set "legacy_password_quoting" = true`)
}
