package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomServerLimitsToTeamsUltimate(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Integer("custom_server_limit").Nullable()
	})
}
