alter table "scheduled_volume_backups"
    alter column "timeout" type integer,
    alter column "timeout" set not null,
    alter column "timeout" set default '36000',
    alter column "timeout" drop identity if exists;
comment on column "scheduled_volume_backups"."timeout" is NULL;
