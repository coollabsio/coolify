-- no transaction
alter table "applications"
    alter column "max_restart_count" type integer,
    alter column "max_restart_count" set not null,
    alter column "max_restart_count" set default '0',
    alter column "max_restart_count" drop identity if exists;
comment on column "applications"."max_restart_count" is NULL;
alter table "application_previews"
    alter column "max_restart_count" type integer,
    alter column "max_restart_count" set not null,
    alter column "max_restart_count" set default '0',
    alter column "max_restart_count" drop identity if exists;
comment on column "application_previews"."max_restart_count" is NULL;
alter table "service_applications"
    alter column "max_restart_count" type integer,
    alter column "max_restart_count" set not null,
    alter column "max_restart_count" set default '0',
    alter column "max_restart_count" drop identity if exists;
comment on column "service_applications"."max_restart_count" is NULL;
-- go
