package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func disableHealtcheckByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(false).Change()
	})
}
