-- unless table webhook_notification_settings
create table if not exists "webhook_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "webhook_enabled" boolean not null default '0',
    "webhook_url" text null,
    "deployment_success_webhook_notifications" boolean not null default '0',
    "deployment_failure_webhook_notifications" boolean not null default '1',
    "status_change_webhook_notifications" boolean not null default '0',
    "backup_success_webhook_notifications" boolean not null default '0',
    "backup_failure_webhook_notifications" boolean not null default '1',
    "scheduled_task_success_webhook_notifications" boolean not null default '0',
    "scheduled_task_failure_webhook_notifications" boolean not null default '1',
    "docker_cleanup_success_webhook_notifications" boolean not null default '0',
    "docker_cleanup_failure_webhook_notifications" boolean not null default '1',
    "server_disk_usage_webhook_notifications" boolean not null default '1',
    "server_reachable_webhook_notifications" boolean not null default '0',
    "server_unreachable_webhook_notifications" boolean not null default '1',
    "server_patch_webhook_notifications" boolean not null default '0',
    "traefik_outdated_webhook_notifications" boolean not null default '1'
);
alter table "webhook_notification_settings" add constraint "webhook_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "webhook_notification_settings" add constraint "webhook_notification_settings_team_id_unique" unique ("team_id");
-- end
insert into "webhook_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing;
