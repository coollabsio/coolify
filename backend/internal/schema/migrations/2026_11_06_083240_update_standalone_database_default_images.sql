alter table "standalone_postgresqls"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'postgres:18-alpine',
    alter column "image" drop identity if exists;
comment on column "standalone_postgresqls"."image" is NULL;
alter table "standalone_redis"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'redis:8',
    alter column "image" drop identity if exists;
comment on column "standalone_redis"."image" is NULL;
alter table "standalone_mongodbs"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'mongo:9',
    alter column "image" drop identity if exists;
comment on column "standalone_mongodbs"."image" is NULL;
alter table "standalone_mysqls"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'mysql:9.7',
    alter column "image" drop identity if exists;
comment on column "standalone_mysqls"."image" is NULL;
alter table "standalone_mariadbs"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'mariadb:12.3',
    alter column "image" drop identity if exists;
comment on column "standalone_mariadbs"."image" is NULL;
alter table "standalone_clickhouses"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'clickhouse/clickhouse-server:26.8',
    alter column "image" drop identity if exists;
comment on column "standalone_clickhouses"."image" is NULL;
