alter table "applications"
    alter column "health_check_enabled" type boolean,
    alter column "health_check_enabled" set not null,
    alter column "health_check_enabled" set default '0',
    alter column "health_check_enabled" drop identity if exists;
comment on column "applications"."health_check_enabled" is NULL;
