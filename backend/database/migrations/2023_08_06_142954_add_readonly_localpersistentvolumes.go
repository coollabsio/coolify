package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addReadonlyLocalpersistentvolumes(ctx context.Context) error {
	return schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.Boolean("is_readonly").Default(false)
	})
}
