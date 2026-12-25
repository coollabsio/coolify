-- unless table ntfy_notification_settings
create table if not exists "ntfy_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "ntfy_enabled" boolean not null default '0',
    "ntfy_url" text null,
    "ntfy_topic" text null,
    "ntfy_token" text null,
    "ntfy_username" text null,
    "ntfy_password" text null,
    "ntfy_auth_method" varchar(255) not null default 'basic',
    "ntfy_priority_success_events" smallint not null default '2',
    "ntfy_priority_info_events" smallint not null default '3',
    "ntfy_priority_warning_events" smallint not null default '4',
    "ntfy_priority_error_events" smallint not null default '5',
    "deployment_success_ntfy_notifications" boolean not null default '0',
    "deployment_failure_ntfy_notifications" boolean not null default '1',
    "status_change_ntfy_notifications" boolean not null default '0',
    "restart_limit_reached_ntfy_notifications" boolean not null default '1',
    "backup_success_ntfy_notifications" boolean not null default '0',
    "backup_failure_ntfy_notifications" boolean not null default '1',
    "scheduled_task_success_ntfy_notifications" boolean not null default '0',
    "scheduled_task_failure_ntfy_notifications" boolean not null default '1',
    "docker_cleanup_success_ntfy_notifications" boolean not null default '0',
    "docker_cleanup_failure_ntfy_notifications" boolean not null default '1',
    "server_disk_usage_ntfy_notifications" boolean not null default '1',
    "server_reachable_ntfy_notifications" boolean not null default '0',
    "server_unreachable_ntfy_notifications" boolean not null default '1',
    "server_patch_ntfy_notifications" boolean not null default '0',
    "server_auto_update_ntfy_notifications" boolean not null default '1',
    "traefik_outdated_ntfy_notifications" boolean not null default '1',
    "image_vulnerabilities_ntfy_notifications" boolean not null default '0'
);
alter table "ntfy_notification_settings" add constraint "ntfy_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "ntfy_notification_settings" add constraint "ntfy_notification_settings_team_id_unique" unique ("team_id");
-- end
insert into "ntfy_notification_settings" ("team_id") select "id" from "teams" order by "id" on conflict ("team_id") do nothing;
