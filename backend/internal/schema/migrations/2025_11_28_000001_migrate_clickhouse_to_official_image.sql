alter table "standalone_clickhouses" add column if not exists "clickhouse_db" varchar(255) not null default 'default';
alter table "standalone_clickhouses"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'clickhouse/clickhouse-server:25.11',
    alter column "image" drop identity if exists;
comment on column "standalone_clickhouses"."image" is NULL;
update "standalone_clickhouses" set "image" = 'clickhouse/clickhouse-server:25.11', "clickhouse_db" = COALESCE(clickhouse_db, 'default'), "updated_at" = date_trunc('second', now()) where ("image"::text like '%bitnami/clickhouse%' or "image"::text like '%bitnamilegacy/clickhouse%') and "standalone_clickhouses"."deleted_at" is null;
update "local_persistent_volumes" set "mount_path" = '/var/lib/clickhouse', "updated_at" = date_trunc('second', now()) where "resource_type" = 'App\Models\StandaloneClickhouse' and "mount_path" = '/bitnami/clickhouse';
