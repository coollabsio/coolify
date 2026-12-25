create table "slack_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "slack_enabled" boolean not null default '0',
    "slack_webhook_url" text null,
    "deployment_success_slack_notifications" boolean not null default '0',
    "deployment_failure_slack_notifications" boolean not null default '1',
    "status_change_slack_notifications" boolean not null default '0',
    "backup_success_slack_notifications" boolean not null default '0',
    "backup_failure_slack_notifications" boolean not null default '1',
    "scheduled_task_success_slack_notifications" boolean not null default '0',
    "scheduled_task_failure_slack_notifications" boolean not null default '1',
    "docker_cleanup_success_slack_notifications" boolean not null default '0',
    "docker_cleanup_failure_slack_notifications" boolean not null default '1',
    "server_disk_usage_slack_notifications" boolean not null default '1',
    "server_reachable_slack_notifications" boolean not null default '0',
    "server_unreachable_slack_notifications" boolean not null default '1'
);
alter table "slack_notification_settings" add constraint "slack_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "slack_notification_settings" add constraint "slack_notification_settings_team_id_unique" unique ("team_id");
insert into "slack_notification_settings" ("team_id") select "id" from "teams" order by "id";
