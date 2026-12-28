package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addReplicasToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.SmallInteger("replicas").Default(1)
	})
}
