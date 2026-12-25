alter table "server_settings"
    alter column "server_timezone" type varchar(255),
    alter column "server_timezone" set not null,
    alter column "server_timezone" set default 'UTC',
    alter column "server_timezone" drop identity if exists;
comment on column "server_settings"."server_timezone" is NULL;
update "server_settings" set "server_timezone" = 'UTC' where "server_timezone" is null or "server_timezone" = '';
