package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addResourceableColumnsToEnvironmentVariablesTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.String("resourceable_type").Nullable()
		table.ForeignID("resourceable_id").Nullable()
		table.Index("resourceable_type", "resourceable_id")
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\Application', "resourceable_id" = application_id where "application_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\Service', "resourceable_id" = service_id where "service_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandalonePostgresql', "resourceable_id" = standalone_postgresql_id where "standalone_postgresql_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneRedis', "resourceable_id" = standalone_redis_id where "standalone_redis_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMongodb', "resourceable_id" = standalone_mongodb_id where "standalone_mongodb_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMysql', "resourceable_id" = standalone_mysql_id where "standalone_mysql_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMariadb', "resourceable_id" = standalone_mariadb_id where "standalone_mariadb_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneKeydb', "resourceable_id" = standalone_keydb_id where "standalone_keydb_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneDragonfly', "resourceable_id" = standalone_dragonfly_id where "standalone_dragonfly_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneClickhouse', "resourceable_id" = standalone_clickhouse_id where "standalone_clickhouse_id" is not null`); err != nil {
		return err
	}
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.DropColumn("application_id", "service_id", "standalone_postgresql_id", "standalone_redis_id", "standalone_mongodb_id", "standalone_mysql_id", "standalone_mariadb_id", "standalone_keydb_id", "standalone_dragonfly_id", "standalone_clickhouse_id")
	})
}
