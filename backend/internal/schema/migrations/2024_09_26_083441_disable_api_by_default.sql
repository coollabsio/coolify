alter table "instance_settings"
    alter column "is_api_enabled" type boolean,
    alter column "is_api_enabled" set not null,
    alter column "is_api_enabled" set default '0',
    alter column "is_api_enabled" drop identity if exists;
comment on column "instance_settings"."is_api_enabled" is NULL;
