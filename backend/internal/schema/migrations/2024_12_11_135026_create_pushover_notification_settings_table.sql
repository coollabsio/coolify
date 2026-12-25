create table "pushover_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "pushover_enabled" boolean not null default '0',
    "pushover_user_key" text null,
    "pushover_api_token" text null,
    "deployment_success_pushover_notifications" boolean not null default '0',
    "deployment_failure_pushover_notifications" boolean not null default '1',
    "status_change_pushover_notifications" boolean not null default '0',
    "backup_success_pushover_notifications" boolean not null default '0',
    "backup_failure_pushover_notifications" boolean not null default '1',
    "scheduled_task_success_pushover_notifications" boolean not null default '0',
    "scheduled_task_failure_pushover_notifications" boolean not null default '1',
    "docker_cleanup_success_pushover_notifications" boolean not null default '0',
    "docker_cleanup_failure_pushover_notifications" boolean not null default '1',
    "server_disk_usage_pushover_notifications" boolean not null default '1',
    "server_reachable_pushover_notifications" boolean not null default '0',
    "server_unreachable_pushover_notifications" boolean not null default '1'
);
alter table "pushover_notification_settings" add constraint "pushover_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "pushover_notification_settings" add constraint "pushover_notification_settings_team_id_unique" unique ("team_id");
insert into "pushover_notification_settings" ("team_id") select "id" from "teams" order by "id";
