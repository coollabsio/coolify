alter table "teams"
    alter column "smtp_notifications_deployments" type boolean,
    alter column "smtp_notifications_deployments" set not null,
    alter column "smtp_notifications_deployments" set default '1',
    alter column "smtp_notifications_deployments" drop identity if exists;
alter table "teams"
    alter column "smtp_notifications_status_changes" type boolean,
    alter column "smtp_notifications_status_changes" set not null,
    alter column "smtp_notifications_status_changes" set default '1',
    alter column "smtp_notifications_status_changes" drop identity if exists;
comment on column "teams"."smtp_notifications_deployments" is NULL;
comment on column "teams"."smtp_notifications_status_changes" is NULL;
