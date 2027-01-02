package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsGzipEnabledToServices(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_gzip_enabled").Default(true)
	})
}
