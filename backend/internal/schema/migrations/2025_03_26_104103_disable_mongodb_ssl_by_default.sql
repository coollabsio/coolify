alter table "standalone_mongodbs"
    alter column "enable_ssl" type boolean,
    alter column "enable_ssl" set not null,
    alter column "enable_ssl" set default '0',
    alter column "enable_ssl" drop identity if exists;
comment on column "standalone_mongodbs"."enable_ssl" is NULL;
