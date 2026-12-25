alter table "environment_variables" add column "resourceable_type" varchar(255) null;
alter table "environment_variables" add column "resourceable_id" bigint null;
create index "environment_variables_resourceable_type_resourceable_id_index" on "environment_variables" ("resourceable_type", "resourceable_id");
update "environment_variables" set "resourceable_type" = 'App\Models\Application', "resourceable_id" = application_id where "application_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\Service', "resourceable_id" = service_id where "service_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandalonePostgresql', "resourceable_id" = standalone_postgresql_id where "standalone_postgresql_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneRedis', "resourceable_id" = standalone_redis_id where "standalone_redis_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMongodb', "resourceable_id" = standalone_mongodb_id where "standalone_mongodb_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMysql', "resourceable_id" = standalone_mysql_id where "standalone_mysql_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneMariadb', "resourceable_id" = standalone_mariadb_id where "standalone_mariadb_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneKeydb', "resourceable_id" = standalone_keydb_id where "standalone_keydb_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneDragonfly', "resourceable_id" = standalone_dragonfly_id where "standalone_dragonfly_id" is not null;
update "environment_variables" set "resourceable_type" = 'App\Models\StandaloneClickhouse', "resourceable_id" = standalone_clickhouse_id where "standalone_clickhouse_id" is not null;
alter table "environment_variables"
    drop column "application_id",
    drop column "service_id",
    drop column "standalone_postgresql_id",
    drop column "standalone_redis_id",
    drop column "standalone_mongodb_id",
    drop column "standalone_mysql_id",
    drop column "standalone_mariadb_id",
    drop column "standalone_keydb_id",
    drop column "standalone_dragonfly_id",
    drop column "standalone_clickhouse_id";
