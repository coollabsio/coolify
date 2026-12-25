-- unless table gotify_notification_settings
create table if not exists "gotify_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "gotify_enabled" boolean not null default '0',
    "gotify_url" text null,
    "gotify_token" text null,
    "deployment_success_gotify_notifications" boolean not null default '0',
    "deployment_failure_gotify_notifications" boolean not null default '1',
    "status_change_gotify_notifications" boolean not null default '0',
    "restart_limit_reached_gotify_notifications" boolean not null default '1',
    "backup_success_gotify_notifications" boolean not null default '0',
    "backup_failure_gotify_notifications" boolean not null default '1',
    "scheduled_task_success_gotify_notifications" boolean not null default '0',
    "scheduled_task_failure_gotify_notifications" boolean not null default '1',
    "docker_cleanup_success_gotify_notifications" boolean not null default '0',
    "docker_cleanup_failure_gotify_notifications" boolean not null default '1',
    "server_disk_usage_gotify_notifications" boolean not null default '1',
    "server_reachable_gotify_notifications" boolean not null default '0',
    "server_unreachable_gotify_notifications" boolean not null default '1',
    "server_patch_gotify_notifications" boolean not null default '0',
    "server_auto_update_gotify_notifications" boolean not null default '1',
    "traefik_outdated_gotify_notifications" boolean not null default '1',
    "image_vulnerabilities_gotify_notifications" boolean not null default '0',
    "failure_count" integer not null default '0'
);
alter table "gotify_notification_settings" add constraint "gotify_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "gotify_notification_settings" add constraint "gotify_notification_settings_team_id_unique" unique ("team_id");
-- end
insert into "gotify_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing;
