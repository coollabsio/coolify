package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerForceDisabledField(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("force_disabled").Default(false)
	})
}
