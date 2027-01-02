package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerMetrics(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Boolean("is_metrics_enabled").Default(true)
	})
}
