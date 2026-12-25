alter table "standalone_postgresqls" add column "postgres_conf" text null;
alter table "standalone_postgresqls"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'postgres:16-alpine',
    alter column "image" drop identity if exists;
comment on column "standalone_postgresqls"."image" is NULL;
