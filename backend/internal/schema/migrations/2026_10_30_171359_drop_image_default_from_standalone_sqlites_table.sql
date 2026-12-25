alter table "standalone_sqlites"
    alter column "image" type varchar(255),
    alter column "image" set not null,
    alter column "image" drop default,
    alter column "image" drop identity if exists;
comment on column "standalone_sqlites"."image" is NULL;
