package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("exclude_from_status").Default(false)
		table.Boolean("required_fqdn").Default(false)
		table.String("image").Nullable()
	})
}
