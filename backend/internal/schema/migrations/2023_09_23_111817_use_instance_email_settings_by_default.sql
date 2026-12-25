alter table "teams"
    alter column "use_instance_email_settings" type boolean,
    alter column "use_instance_email_settings" set not null,
    alter column "use_instance_email_settings" set default '1',
    alter column "use_instance_email_settings" drop identity if exists;
comment on column "teams"."use_instance_email_settings" is NULL;
