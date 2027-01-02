package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func migrateClickhouseToOfficialImage(ctx context.Context) error {
	if err := addMissing(ctx, "standalone_clickhouses", "clickhouse_db", func(table *schema.Blueprint) {
		table.String("clickhouse_db").Default("default")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.String("image").Default("clickhouse/clickhouse-server:25.11").Change()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_clickhouses" set "image" = 'clickhouse/clickhouse-server:25.11', "clickhouse_db" = COALESCE(clickhouse_db, 'default'), "updated_at" = date_trunc('second', now()) where ("image"::text like '%bitnami/clickhouse%' or "image"::text like '%bitnamilegacy/clickhouse%') and "standalone_clickhouses"."deleted_at" is null`); err != nil {
		return err
	}
	return exec(ctx, `update "local_persistent_volumes" set "mount_path" = '/var/lib/clickhouse', "updated_at" = date_trunc('second', now()) where "resource_type" = 'App\Models\StandaloneClickhouse' and "mount_path" = '/bitnami/clickhouse'`)
}
