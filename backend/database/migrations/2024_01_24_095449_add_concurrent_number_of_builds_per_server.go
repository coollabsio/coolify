package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addConcurrentNumberOfBuildsPerServer(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Integer("concurrent_builds").Default(2)
	})
}
