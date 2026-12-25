alter table "standalone_redis"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'valkey/valkey:9-alpine',
    alter column "image" drop identity if exists;
comment on column "standalone_redis"."image" is NULL;
