alter table "application_settings"
    alter column "is_env_sorting_enabled" type boolean,
    alter column "is_env_sorting_enabled" set not null,
    alter column "is_env_sorting_enabled" set default '0',
    alter column "is_env_sorting_enabled" drop identity if exists;
comment on column "application_settings"."is_env_sorting_enabled" is NULL;
