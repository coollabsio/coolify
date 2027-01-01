package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateClickhouseImage(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.String("image").Default("bitnamilegacy/clickhouse").Change()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "standalone_clickhouses" set "image" = 'bitnamilegacy/clickhouse' where "image" = 'bitnami/clickhouse'`)
}
