alter table "standalone_postgresqls"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" set default 'postgres:19-alpine',
    alter column "image" drop identity if exists;
comment on column "standalone_postgresqls"."image" is NULL;
