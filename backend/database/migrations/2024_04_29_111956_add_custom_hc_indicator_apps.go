package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomHcIndicatorApps(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("custom_healthcheck_found").Default(false)
	})
}
