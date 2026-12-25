alter table "server_settings"
    alter column "is_sentinel_enabled" type boolean,
    alter column "is_sentinel_enabled" set not null,
    alter column "is_sentinel_enabled" set default '1',
    alter column "is_sentinel_enabled" drop identity if exists;
comment on column "server_settings"."is_sentinel_enabled" is NULL;
