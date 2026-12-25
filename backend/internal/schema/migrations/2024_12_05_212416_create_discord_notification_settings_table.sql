create table "discord_notification_settings" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "discord_enabled" boolean not null default '0',
    "discord_webhook_url" text null,
    "deployment_success_discord_notifications" boolean not null default '0',
    "deployment_failure_discord_notifications" boolean not null default '1',
    "status_change_discord_notifications" boolean not null default '0',
    "backup_success_discord_notifications" boolean not null default '0',
    "backup_failure_discord_notifications" boolean not null default '1',
    "scheduled_task_success_discord_notifications" boolean not null default '0',
    "scheduled_task_failure_discord_notifications" boolean not null default '1',
    "docker_cleanup_success_discord_notifications" boolean not null default '0',
    "docker_cleanup_failure_discord_notifications" boolean not null default '1',
    "server_disk_usage_discord_notifications" boolean not null default '1',
    "server_reachable_discord_notifications" boolean not null default '0',
    "server_unreachable_discord_notifications" boolean not null default '1'
);
alter table "discord_notification_settings" add constraint "discord_notification_settings_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "discord_notification_settings" add constraint "discord_notification_settings_team_id_unique" unique ("team_id");
