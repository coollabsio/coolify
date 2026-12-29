package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDynamicTimeoutForDeployments(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("dynamic_timeout").Default(3600)
	})
}
