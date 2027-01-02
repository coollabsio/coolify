package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPublicPortToServiceDatabases(ctx context.Context) error {
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Integer("public_port").Nullable()
		table.Boolean("is_public").Default(false)
	})
}
