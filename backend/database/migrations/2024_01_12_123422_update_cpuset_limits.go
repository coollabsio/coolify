package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateCpusetLimits(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.String("limits_cpuset").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "applications" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "applications"."deleted_at" is null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_postgresqls" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_postgresqls"."deleted_at" is null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_redis" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_redis"."deleted_at" is null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_mariadbs" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mariadbs"."deleted_at" is null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_mysqls" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mysqls"."deleted_at" is null`); err != nil {
		return err
	}
	return exec(ctx, `update "standalone_mongodbs" set "limits_cpuset" = null, "updated_at" = date_trunc('second', now()) where "limits_cpuset" = '0' and "standalone_mongodbs"."deleted_at" is null`)
}
