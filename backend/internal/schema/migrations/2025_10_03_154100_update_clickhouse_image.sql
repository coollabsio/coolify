alter table "standalone_clickhouses"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'bitnamilegacy/clickhouse',
    alter column "image" drop identity if exists;
comment on column "standalone_clickhouses"."image" is NULL;
update "standalone_clickhouses" set "image" = 'bitnamilegacy/clickhouse' where "image" = 'bitnami/clickhouse';
