package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSoftDeleteToServers(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.SoftDeletes()
	})
}
