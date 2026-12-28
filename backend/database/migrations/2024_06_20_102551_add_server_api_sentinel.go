package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerApiSentinel(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_server_api_enabled").Default(false)
	})
}
