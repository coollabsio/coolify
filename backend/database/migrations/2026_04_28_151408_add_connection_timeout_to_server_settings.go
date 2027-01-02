package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addConnectionTimeoutToServerSettings(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("connection_timeout").Default(10)
	})
}
