alter table "instance_settings"
    alter column "smtp_from_address" type text,
    alter column "smtp_from_address" drop not null,
    alter column "smtp_from_address" drop default,
    alter column "smtp_from_address" drop identity if exists;
alter table "instance_settings"
    alter column "smtp_from_name" type text,
    alter column "smtp_from_name" drop not null,
    alter column "smtp_from_name" drop default,
    alter column "smtp_from_name" drop identity if exists;
alter table "instance_settings"
    alter column "smtp_recipients" type text,
    alter column "smtp_recipients" drop not null,
    alter column "smtp_recipients" drop default,
    alter column "smtp_recipients" drop identity if exists;
alter table "instance_settings"
    alter column "smtp_host" type text,
    alter column "smtp_host" drop not null,
    alter column "smtp_host" drop default,
    alter column "smtp_host" drop identity if exists;
alter table "instance_settings"
    alter column "smtp_username" type text,
    alter column "smtp_username" drop not null,
    alter column "smtp_username" drop default,
    alter column "smtp_username" drop identity if exists;
comment on column "instance_settings"."smtp_from_address" is NULL;
comment on column "instance_settings"."smtp_from_name" is NULL;
comment on column "instance_settings"."smtp_recipients" is NULL;
comment on column "instance_settings"."smtp_host" is NULL;
comment on column "instance_settings"."smtp_username" is NULL;
-- go
