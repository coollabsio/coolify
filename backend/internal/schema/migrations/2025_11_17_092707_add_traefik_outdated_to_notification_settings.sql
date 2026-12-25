alter table "discord_notification_settings" add column if not exists "traefik_outdated_discord_notifications" boolean not null default '1';
alter table "slack_notification_settings" add column if not exists "traefik_outdated_slack_notifications" boolean not null default '1';
alter table "webhook_notification_settings" add column if not exists "traefik_outdated_webhook_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column if not exists "traefik_outdated_telegram_notifications" boolean not null default '1';
alter table "pushover_notification_settings" add column if not exists "traefik_outdated_pushover_notifications" boolean not null default '1';
